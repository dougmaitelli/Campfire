package runtime

import (
	"bytes"
	"testing"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"github.com/tetratelabs/wazero/experimental/wazerotest"
)

func TestServerInputsAreScopedAndIndependent(t *testing.T) {
	s := sandbox{Invocation: runtimeInvocation()}
	s.Server = ServerInfo{
		ID: s.Trigger.ServerID(), Name: "Hidden",
		Metrics:  &ServerMetrics{CPUPercent: new(0.0), DiskBytes: new(int64(42)), DiskAccounting: model.DiskAccountingProject},
		Settings: &ServerSettings{CPULimit: 2, MemoryMB: 512, DiskMB: 2048, RestartPolicy: "no", GameIntegration: true},
		GameState: &ServerGameState{Players: new(0), Capacity: new(20), Fields: map[string]any{
			"players": []any{"Alex", "Sam"}, "game_version": "1.20", "mode.pvp": false,
		}},
	}

	mem := wazerotest.NewFixedMemory(65536)
	mod := wazerotest.NewModule(mem)
	read := func(key string, capacity uint32) int32 {
		mem.WriteString(0, key)
		return s.read(t.Context(), mod, 0, uint32(len(key)), 256, capacity)
	}

	for _, tc := range []struct{ grant, key, want string }{
		{"servers.metrics", "server.metrics", `{"cpu_percent":0,"disk_bytes":42,"disk_accounting":"project"}`},
		{"servers.settings", "server.settings", `{"cpu_limit":2,"memory_mb":512,"disk_mb":2048,"restart_policy":"no","game_integration":true}`},
		{"servers.game_state", "server.game_state", `{"players":0,"capacity":20,"fields":{"game_version":"1.20","mode.pvp":false,"players":["Alex","Sam"]}}`},
		{"servers.game_state", "server.game_state.players", "0"},
		{"servers.game_state", "server.game_state.capacity", "20"},
		{"servers.game_state", "server.game_state.fields.players", `["Alex","Sam"]`},
		{"servers.game_state", "server.game_state.fields.game_version", `"1.20"`},
		{"servers.game_state", "server.game_state.fields.mode.pvp", "false"},
	} {
		s.Manifest.Permissions = []string{"servers.read", "events.game"}

		if read(tc.key, 256) != -2 {
			t.Fatalf("legacy grants exposed %s", tc.key)
		}

		s.Manifest.Permissions = []string{tc.grant}
		if read("server.name", 256) != -2 || read("server.id", 256) != -2 {
			t.Fatalf("%s implied servers.read", tc.grant)
		}

		mem.Bytes[256] = '!'

		size := read(tc.key, 0)
		if size != int32(len(tc.want)) || read(tc.key, uint32(size-1)) != size || mem.Bytes[256] != '!' {
			t.Fatalf("invalid size probe or partial write for %s", tc.key)
		}

		if n := read(tc.key, uint32(size)); n != size || string(mem.Bytes[256:256+n]) != tc.want {
			t.Fatalf("incorrect %s: %q", tc.key, mem.Bytes[256:256+size])
		}

		s.Server.ID = "unassigned"

		if read(tc.key, 256) != -2 {
			t.Fatalf("cross-server read of %s", tc.key)
		}

		s.Server.ID = s.Trigger.ServerID()
	}

	s.Manifest.Permissions = []string{"servers.settings", "servers.metrics", "servers.game_state"}
	s.Server = ServerInfo{ID: s.Trigger.ServerID(), GameState: &ServerGameState{Capacity: new(20)}}

	for _, key := range []string{"server.metrics", "server.game_state.players", "server.game_state.fields.players"} {
		if read(key, 256) != -1 {
			t.Fatalf("unknown value for %s must be missing", key)
		}
	}

	s.Server.GameState = nil

	if read("server.game_state", 256) != -1 || read("server.game_state.fields.", 256) != -2 || read("server.settings.variables", 256) != -2 {
		t.Fatal("unavailable snapshot and invalid keys were not distinguished")
	}
}

func TestGameStateAvailableToWasmActionWithoutEventGrant(t *testing.T) {
	// Copy a custom list from the game snapshot into private storage.
	const key = "server.game_state.fields.names"

	guest := testGuest{imports: []string{"read", "put"}, data: []byte(key), code: []byte{
		0x41, byte(len(key) - 5), 0x41, 5, 0x41, 32,
		0x41, 0, 0x41, byte(len(key)), 0x41, 32, 0x41, 32, 0x10, 0,
		0x10, 1,
	}}

	var stored []byte

	in := Invocation{
		Manifest: plugins.Manifest{
			Permissions: []string{"servers.game_state", "storage"},
			Actions:     []plugins.Action{{ID: "report", Name: "Report", Triggers: []plugins.ActionMode{plugins.ActionManual}}},
		},
		Trigger: &plugins.ActionTrigger{ActionID: "report", Server: "oak", RunID: "one", Mode: plugins.ActionManual},
		Server:  ServerInfo{ID: "oak", GameState: &ServerGameState{Fields: map[string]any{"names": []any{"Alex", "Sam"}}}},
		Put: func(_ string, data []byte) error {
			stored = bytes.Clone(data)
			return nil
		},
	}
	if err := Execute(t.Context(), guest.module(), in); err != nil || string(stored) != `["Alex","Sam"]` {
		t.Fatalf("WASM action stored %q: %v", stored, err)
	}
}
