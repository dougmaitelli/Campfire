package runtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/experimental/wazerotest"

	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/model"
)

func runtimeInvocation() Invocation {
	return Invocation{
		Manifest: plugins.Manifest{Permissions: []string{"events.power"}},
		Trigger:  &plugins.EventTrigger{Event: serverevents.Event{ID: "event-one", ServerID: "server-one", Category: serverevents.PowerEvents, Title: "Started"}},
	}
}

// Assemble tiny, real modules without requiring a WASM toolchain in panel CI.
// Type indices: 0 = handle and server operations, 1 = read/put/header/notify, 2 = http.
type testGuest struct {
	imports                   []string
	table, memory, data, code []byte
	elements, dataSegments    []byte
}

func wasmVector(b []byte) []byte {
	return append(binary.AppendUvarint(nil, uint64(len(b))), b...)
}

func (g testGuest) module() []byte {
	wasm := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, data []byte) {
		wasm = append(wasm, id)
		wasm = append(wasm, wasmVector(data)...)
	}
	section(1, []byte{3, 0x60, 0, 1, 0x7f, 0x60, 4, 0x7f, 0x7f, 0x7f, 0x7f, 1, 0x7f,
		0x60, 8, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 1, 0x7f})

	if len(g.imports) != 0 {
		imports := binary.AppendUvarint(make([]byte, 0, 2+18*len(g.imports)), uint64(len(g.imports)))
		for _, name := range g.imports {
			imports = append(imports, "\x08campfire"...)
			imports = append(imports, wasmVector([]byte(name))...)

			index := byte(1)

			switch name {
			case "http":
				index = 2
			case "server_start", "server_stop", "server_restart", "server_kill", "server_backup":
				index = 0
			}

			imports = append(imports, 0, index)
		}

		section(2, imports)
	}

	section(3, []byte{1, 0})

	if g.table != nil {
		section(4, g.table)
	}

	if g.memory == nil {
		g.memory = []byte{1, 0, 1}
	}

	section(5, g.memory)
	section(7, binary.AppendUvarint([]byte("\x02\x06memory\x02\x00\x06handle\x00"), uint64(len(g.imports))))

	if g.elements != nil {
		section(9, g.elements)
	}

	body := append([]byte{0}, g.code...)
	section(10, append([]byte{1}, wasmVector(append(body, 0x0b))...))

	if g.data != nil {
		g.dataSegments = append([]byte{1, 0, 0x41, 0, 0x0b}, wasmVector(g.data)...)
	}

	if g.dataSegments != nil {
		section(11, g.dataSegments)
	}

	return wasm
}

func TestSandboxLinkPolicy(t *testing.T) {
	in := runtimeInvocation()
	returnZero := []byte{0x41, 0}
	guest := func(name string) []byte {
		return testGuest{imports: []string{name}, code: returnZero}.module()
	}

	read := guest("read")
	if err := ValidateModule(t.Context(), read, in.Manifest); err != nil {
		t.Fatal(err)
	}

	for name, wasm := range map[string][]byte{
		"unknown function":    guest("exec"),
		"unknown module":      bytes.Replace(read, []byte("campfire"), []byte("wasi_env"), 1),
		"wrong signature":     bytes.Replace(read, []byte("read\x00\x01"), []byte("read\x00\x02"), 1),
		"imported global":     bytes.Replace(read, []byte("read\x00\x01"), []byte("read\x03\x7f"), 1),
		"missing memory":      bytes.Replace(read, []byte("memory"), []byte("absent"), 1),
		"missing handle":      bytes.Replace(read, []byte("handle"), []byte("_start"), 1),
		"ungranted storage":   guest("put"),
		"invalid instruction": testGuest{code: []byte{0xff}}.module(),
		"ungranted network":   guest("http"),
		"ungranted headers":   guest("header"),
		"ungranted notice":    guest("notify"),
		"ungranted start":     guest("server_start"),
		"ungranted action":    guest("server_restart"),
		"unbounded table":     testGuest{table: []byte{1, 0x70, 0, 1}, code: returnZero}.module(),
		"large table":         testGuest{table: []byte{1, 0x70, 1, 1, 0x81, 0x20}, code: returnZero}.module(),
		"large memory":        testGuest{memory: []byte{1, 0, 0x81, 4}, code: returnZero}.module(),
		"large maximum":       testGuest{memory: []byte{1, 1, 1, 0x81, 4}, code: returnZero}.module(),
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateModule(t.Context(), wasm, in.Manifest); !errors.Is(err, ErrFailed) {
				t.Fatalf("validation returned %v", err)
			}

			if err := Execute(t.Context(), wasm, in); !errors.Is(err, ErrFailed) {
				t.Fatalf("execution returned %v", err)
			}
		})
	}
}

func TestSandboxNotify(t *testing.T) {
	in := runtimeInvocation()
	in.Manifest.Permissions = append(in.Manifest.Permissions, "notifications.send", "storage", "http", "servers.power", "servers.backup")
	in.Manifest.Network.Hosts = []string{"example.org"}

	// notify("Ready", "Started") alongside every other API v1 import.
	call := []byte{0x41, 0, 0x41, 5, 0x41, 5, 0x41, 7, 0x10, 4}
	guest := testGuest{
		imports: []string{"read", "put", "header", "http", "notify", "server_start", "server_stop", "server_restart", "server_kill", "server_backup"},
		data:    []byte("ReadyStarted"), code: call,
	}

	if err := ValidateModule(t.Context(), guest.module(), in.Manifest); err != nil {
		t.Fatal(err)
	}

	// An unavailable staging callback must fail even if the guest ignores -2.
	guest.code = append(call, 0x1a, 0x41, 0)
	if err := Execute(t.Context(), guest.module(), in); !errors.Is(err, ErrFailed) {
		t.Fatalf("missing callback: %v", err)
	}

	var notices []plugins.Notice

	in.Notify = func(n plugins.Notice) { notices = append(notices, n) }

	for _, tc := range []struct {
		name string
		tail []byte
		want error
	}{
		{"repeated", append(call, 0x1a, 0x41, 0), ErrFailed},
		{"retry", []byte{0x41, 2}, ErrRetry},
		{"trap", []byte{0}, ErrFailed},
	} {
		guest.code = append(append(call, 0x1a), tc.tail...)
		if err := Execute(t.Context(), guest.module(), in); !errors.Is(err, tc.want) || len(notices) != 0 {
			t.Errorf("%s: notices %v, err %v", tc.name, notices, err)
		}
	}

	guest.code = append(call, 0x1a, 0x41, 0)
	guest.data = []byte("ReadyBad\nmsg")

	if err := Execute(t.Context(), guest.module(), in); !errors.Is(err, ErrFailed) || len(notices) != 0 {
		t.Fatalf("invalid text: notices %v, err %v", notices, err)
	}

	guest.code = call
	guest.data = []byte("ReadyStarted")

	if err := Execute(t.Context(), guest.module(), in); err != nil || len(notices) != 1 || notices[0] != (plugins.Notice{Title: "Ready", Body: "Started"}) {
		t.Fatalf("notices %v, err %v", notices, err)
	}
}

func TestSandboxServerAction(t *testing.T) {
	for _, tc := range []struct {
		name   string
		grant  string
		action model.ServerAction
	}{
		{"server_start", "servers.power", model.ServerActionStart},
		{"server_stop", "servers.power", model.ServerActionStop},
		{"server_restart", "servers.power", model.ServerActionRestart},
		{"server_kill", "servers.power", model.ServerActionKill},
		{"server_backup", "servers.backup", model.ServerActionBackup},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := testGuest{imports: []string{tc.name}, code: []byte{0x10, 0}}
			module := guest.module()
			in := runtimeInvocation()

			other := "servers.backup"
			if tc.grant == other {
				other = "servers.power"
			}

			in.Manifest.Permissions = []string{"events.power", other}
			if err := ValidateModule(t.Context(), module, in.Manifest); !errors.Is(err, ErrFailed) {
				t.Fatalf("linked %s with only %s: %v", tc.name, other, err)
			}

			in.Manifest.Permissions = []string{"events.power", tc.grant}

			var got model.ServerAction

			in.ServerAction = func(action model.ServerAction) { got = action }
			if err := Execute(t.Context(), module, in); err != nil || got != tc.action {
				t.Fatalf("action %v, err %v", got, err)
			}
		})
	}
}

func TestServerActionSharesOneSlotAcrossGrants(t *testing.T) {
	in := runtimeInvocation()
	in.Manifest.Permissions = append(in.Manifest.Permissions, "servers.power", "servers.backup")
	// Call restart, discard the result and continue even if rejected.
	guest := testGuest{imports: []string{"server_restart", "server_kill", "server_backup"}, code: []byte{0x10, 0, 0x1a, 0x41, 0}}
	if err := Execute(t.Context(), guest.module(), in); !errors.Is(err, ErrFailed) {
		t.Fatalf("missing callback: %v", err)
	}

	in.ServerAction = func(model.ServerAction) { t.Fatal("published a failed request") }

	for _, tc := range []struct {
		name string
		tail []byte
		want error
	}{
		{"repeat", []byte{0x10, 0, 0x1a, 0x41, 0}, ErrFailed},
		{"another power action", []byte{0x10, 1, 0x1a, 0x41, 0}, ErrFailed},
		{"backup", []byte{0x10, 2, 0x1a, 0x41, 0}, ErrFailed},
		{"retry", []byte{0x41, 2}, ErrRetry},
		{"trap", []byte{0}, ErrFailed},
	} {
		guest.code = append([]byte{0x10, 0, 0x1a}, tc.tail...)
		if err := Execute(t.Context(), guest.module(), in); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestNotifyRejectedBuffers(t *testing.T) {
	mem := wazerotest.NewFixedMemory(65536)
	mem.WriteString(0, "ReadyStarted")
	mod := wazerotest.NewModule(mem)

	for _, args := range [][4]uint32{{65535, 5, 5, 7}, {0, 5, 65535, 7}, {0, 5, 5, ^uint32(0)}, {0, 0, 5, 7}} {
		s := sandbox{Invocation: runtimeInvocation()}
		s.Notify = func(plugins.Notice) { t.Fatal("staged invalid notice") }

		if got := s.notify(t.Context(), mod, args[0], args[1], args[2], args[3]); got != -2 {
			t.Errorf("notify%v returned %d", args, got)
		}

		if got := s.notify(t.Context(), mod, 0, 5, 5, 7); got != -2 {
			t.Errorf("accepted another call after notify%v failed", args)
		}
	}
}

func TestSandboxActiveSegments(t *testing.T) {
	in := runtimeInvocation()
	elements := []byte{1, 0, 0x41, 1, 0x0b, 1, 0}
	data := []byte{1, 0, 0x41, 3, 0x0b, 1, 42}
	explicitElements := []byte{1, 2, 0, 0x41, 1, 0x0b, 0, 1, 0}
	explicitData := []byte{1, 2, 0, 0x41, 3, 0x0b, 1, 42}

	for _, tc := range []struct {
		name           string
		elements, data []byte
		want           error
	}{
		{"implicit indices", elements, data, nil},
		{"explicit indices", explicitElements, explicitData, nil},
		{"passive elements", []byte{1, 1, 0, 1, 0}, data, ErrFailed},
		{"passive data", elements, []byte{1, 1, 1, 42}, ErrFailed},
		{"table index", []byte{1, 2, 1, 0x41, 1, 0x0b, 0, 1, 0}, data, ErrFailed},
		{"memory index", elements, []byte{1, 2, 1, 0x41, 3, 0x0b, 1, 42}, ErrFailed},
		{"invalid element kind", []byte{1, 2, 0, 0x41, 1, 0x0b, 0x70, 1, 0}, data, ErrFailed},
		{"missing element kind", []byte{1, 2, 0, 0x41, 1, 0x0b, 1, 0}, data, ErrFailed},
		{"i64 offset", elements, []byte{1, 2, 0, 0x42, 3, 0x0b, 1, 42}, ErrFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := testGuest{
				table:        []byte{1, 0x70, 1, 2, 2},
				elements:     tc.elements,
				dataSegments: tc.data,
				// Return table[1] == null || memory[3] != 42.
				code: []byte{0x41, 1, 0x25, 0, 0xd1, 0x41, 3, 0x2d, 0, 0, 0x41, 42, 0x47, 0x72},
			}
			wasm := guest.module()

			if err := ValidateModule(t.Context(), wasm, in.Manifest); !errors.Is(err, tc.want) {
				t.Errorf("validation returned %v, want %v", err, tc.want)
			}

			if err := Execute(t.Context(), wasm, in); !errors.Is(err, tc.want) {
				t.Errorf("execution returned %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSandboxImportSectionLimit(t *testing.T) {
	// Multiple imports can refer to the same host function. The handle
	// function follows them in the index space, including in table entries.
	guest := testGuest{
		imports:  make([]string, sectionEntries+1),
		table:    []byte{1, 0x70, 1, 1, 1},
		elements: binary.AppendUvarint([]byte{1, 0, 0x41, 0, 0x0b, 1}, sectionEntries),
		code:     []byte{0x41, 0},
	}
	for i := range guest.imports {
		guest.imports[i] = "read"
	}

	if boundedModule(guest.module()) != nil {
		t.Fatal("oversized import section would reach the decoder")
	}

	guest.imports = guest.imports[:sectionEntries]
	if err := Execute(t.Context(), guest.module(), runtimeInvocation()); err != nil {
		t.Fatalf("valid repeated imports rejected: %v", err)
	}
}

func TestSandboxLimitsBeforeDecode(t *testing.T) {
	// Implicit and explicit segments share one budget, even if they overlap.
	elements := append([]byte{2, 0, 0x41, 0, 0x0b, 1, 0, 2, 0, 0x41, 0, 0x0b, 0, 0x80, 0x20}, make([]byte, tableEntries)...)

	for name, section := range map[string][]byte{
		"element entries":   append([]byte{9}, wasmVector(elements)...),
		"global vector":     {6, 5, 0xff, 0xff, 0xff, 0xff, 15},
		"parameter vector":  {1, 7, 1, 0x60, 0xff, 0xff, 0xff, 0xff, 15},
		"locals":            {10, 10, 1, 8, 1, 0xff, 0xff, 0xff, 0xff, 15, 0x7f, 0x0b},
		"start":             {8, 1, 0},
		"duplicate section": {5, 3, 1, 0, 1, 5, 3, 1, 0, 1},
		"imported memory":   append([]byte{2, 18, 1}, []byte("\x08campfire\x04read\x02\x00\x01")...),
	} {
		if boundedModule(append([]byte("\x00asm\x01\x00\x00\x00"), section...)) != nil {
			t.Errorf("%s would reach decoder", name)
		}
	}
}

func TestSandboxBoundedTableGrowth(t *testing.T) {
	// table.grow(ref.null func, 1) on a full one-entry table must return -1.
	guest := testGuest{
		table: []byte{1, 0x70, 1, 1, 1},
		code:  []byte{0xd0, 0x70, 0x41, 1, 0xfc, 15, 0, 0x41, 0x7f, 0x47},
	}
	if err := Execute(t.Context(), guest.module(), runtimeInvocation()); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxResultsAndCancellation(t *testing.T) {
	in := runtimeInvocation()
	for _, tc := range []struct {
		code []byte
		want error
	}{
		{[]byte{0x41, 0}, nil}, {[]byte{0x41, 1}, ErrFailed}, {[]byte{0x41, 2}, ErrRetry},
		{[]byte{0x41, 3}, ErrFailed}, {[]byte{0}, ErrFailed}, {[]byte{0x10, 0}, ErrFailed},
		// memory.grow(512) from one initial page must return -1.
		{[]byte{0x41, 0x80, 4, 0x40, 0, 0x41, 0x7f, 0x47}, nil},
	} {
		if got := Execute(t.Context(), testGuest{code: tc.code}.module(), in); !errors.Is(got, tc.want) {
			t.Errorf("%x: got %v, want %v", tc.code, got, tc.want)
		}
	}

	in.Manifest.Permissions = []string{"events.game"}
	if got := Execute(t.Context(), testGuest{code: []byte{0x41, 0}}.module(), in); !errors.Is(got, ErrFailed) {
		t.Fatalf("out-of-scope event accepted: %v", got)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	loop := testGuest{code: []byte{0x03, 0x40, 0x0c, 0, 0x0b, 0x41, 0}}
	if got := Execute(ctx, loop.module(), runtimeInvocation()); !errors.Is(got, ErrFailed) || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("loop returned %v, context %v", got, ctx.Err())
	}
}

func TestSandboxDeadlineBetweenGuestCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()

		r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter())
		defer func() { _ = r.Close(ctx) }()

		// Expire the deadline inside the first host call. Count entries rather
		// than checking just the result: a timeout reported after handle returns
		// would still allow the nested guest function to run.
		calls := 0
		read := func(run context.Context, _, _, _, _ uint32) uint32 {
			calls++
			if calls == 1 {
				<-run.Done()

				return 1
			}

			return 0
		}

		if _, err := r.NewHostModuleBuilder("campfire").NewFunctionBuilder().WithFunc(read).Export("read").Instantiate(ctx); err != nil {
			t.Fatal(err)
		}

		// handle() calls itself once if read() returns 1. No loop instructions.
		guest := testGuest{imports: []string{"read"}, code: []byte{
			0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x10, 0,
			0x04, 0x7f, 0x10, 1, 0x05, 0x41, 0, 0x0b,
		}}

		ctx = experimental.WithFunctionListenerFactory(ctx, new(callDepth))

		mod, err := instantiateGuest(ctx, r, guest.module())
		if err != nil {
			t.Fatal(err)
		}

		run, cancel := context.WithTimeout(ctx, time.Millisecond)
		defer cancel()

		_, err = mod.ExportedFunction("handle").Call(run)
		if err == nil || !errors.Is(run.Err(), context.DeadlineExceeded) || calls != 1 {
			t.Fatalf("expected a trap before re-entry, got %d reads, context %v, call %v", calls, run.Err(), err)
		}
	})
}

func TestSandboxGuestMemoryAndStorage(t *testing.T) {
	// put("title", read("event.title")) through the actual wasm imports.
	guest := testGuest{imports: []string{"read", "put"}, data: []byte("event.title"), code: []byte{
		0x41, 6, 0x41, 5, 0x41, 16,
		0x41, 0, 0x41, 11, 0x41, 16, 0x41, 32, 0x10, 0,
		0x10, 1,
	}}
	in := runtimeInvocation()
	in.Manifest.Permissions = append(in.Manifest.Permissions, "storage")

	var stored string

	in.Put = func(k string, v []byte) error {
		stored = k + "=" + string(v)
		return nil
	}
	if err := Execute(t.Context(), guest.module(), in); err != nil || stored != "title=Started" {
		t.Fatalf("stored %q, err %v", stored, err)
	}

	in.Trigger = &plugins.EventTrigger{Event: serverevents.Event{Category: serverevents.PowerEvents, Title: "Other"}}
	if err := Execute(t.Context(), guest.module(), in); err != nil || stored != "title=Other" {
		t.Fatalf("second invocation stored %q, err %v", stored, err)
	}
}

func TestSandboxReadGrantsAndBuffers(t *testing.T) {
	s := sandbox{Invocation: runtimeInvocation()}
	event := serverevents.Event{ID: "one", ServerID: "server-one", Category: serverevents.PowerEvents, SourceKey: "internal"}
	s.Trigger = &plugins.EventTrigger{Event: event}
	s.Settings = map[string]string{"token": "secret", "foreign": "hidden"}
	s.Manifest.Settings = []plugins.Setting{{Key: "token"}}
	s.Server = ServerInfo{ID: event.ServerID, Name: "Mine"}
	s.Get = func(key string) ([]byte, error) {
		if key == "bad" {
			return nil, errors.New("private error")
		}

		return []byte{0, 0xff}, nil
	}
	mem := wazerotest.NewFixedMemory(65536)
	mod := wazerotest.NewModule(mem)

	read := func(key string, capacity uint32) int32 {
		mem.WriteString(0, key)
		return s.read(t.Context(), mod, 0, uint32(len(key)), 256, capacity)
	}
	if read("server.name", 16) != -2 || read("storage.k", 16) != -2 || read("setting.foreign", 16) != -1 {
		t.Fatal("read outside granted capabilities")
	}

	if read("setting.token", 2) != 6 || mem.Bytes[256] != 0 || read("setting.token", 6) != 6 || string(mem.Bytes[256:262]) != "secret" {
		t.Fatal("short buffer was written, or setting not copied")
	}

	s.Manifest.Permissions = append(s.Manifest.Permissions, "servers.read", "storage")

	if read("storage.k", 16) != 2 || !bytes.Equal(mem.Bytes[256:258], []byte{0, 0xff}) || read("storage.bad", 16) != -2 {
		t.Fatal("storage read lost binary data or ignored failure")
	}

	if read("server.name", 16) != 4 || read("server.address", 16) != -2 || read("event.id", ^uint32(0)) != -2 {
		t.Fatal("server projection or pointer validation failed")
	}

	s.Server.ID = "other"

	if read("server.name", 16) != -2 {
		t.Fatal("different server visible")
	}

	n := read("event", 1024)

	var e serverevents.Event
	if n <= 0 || json.Unmarshal(mem.Bytes[256:256+n], &e) != nil || e.ID != event.ID || e.SourceKey != "" {
		t.Fatal("invalid event projection")
	}

	if read("trigger.kind", 8) != 5 || string(mem.Bytes[256:261]) != "event" || read("action.id", 16) != -2 {
		t.Fatal("event exposed action inputs or lost its trigger kind")
	}

	action := &plugins.ActionTrigger{ActionID: "report", Server: event.ServerID, RunID: "run-one", Mode: plugins.ActionManual}
	s.Trigger = action

	if read("event", 1024) != -2 || read("event.id", 16) != -2 || read("action.schedule_id", 16) != -2 || read("server.name", 16) != -2 {
		t.Fatal("standalone action exposed unrelated data")
	}

	if read("action.run_id", 2) != 7 || string(mem.Bytes[256:261]) != "event" {
		t.Fatal("short action read overwrote output")
	}

	action.ScheduleID = "daily"

	for key, want := range map[string]string{
		"trigger.kind": "manual", "action.id": "report", "action.server_id": event.ServerID,
		"action.run_id": "run-one", "action.schedule_id": "daily",
	} {
		if n := read(key, 16); n != int32(len(want)) || string(mem.Bytes[256:256+n]) != want {
			t.Errorf("wrong Run now projection for %s", key)
		}
	}
}
