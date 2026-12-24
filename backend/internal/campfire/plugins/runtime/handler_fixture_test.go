package runtime

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"testing"
	"testing/fstest"

	"campfire/internal/campfire/plugins"
)

// A handlerFixture keeps only the package and host state between attempts.
type handlerFixture struct {
	pkg      plugins.Package
	settings map[string]string
	server   ServerInfo
	storage  map[string][]byte
	reply    fixtureReply

	allowGet    bool
	allowPut    bool
	allowNotify bool
}

type fixtureReply struct {
	host   string
	status int
}

type fixtureRequest struct {
	method string
	url    string
	header http.Header
	body   []byte
}

type handlerEffects struct {
	notices  []plugins.Notice
	lookups  []string
	requests []fixtureRequest
}

func parseHandler(ctx context.Context, archive []byte) (*handlerFixture, error) {
	pkg, err := plugins.Parse(ctx, archive, ValidateModule)
	if err != nil {
		return nil, err
	}

	return &handlerFixture{pkg: pkg, storage: make(map[string][]byte)}, nil
}

func (f *handlerFixture) run(ctx context.Context, trigger plugins.Trigger) (handlerEffects, error) {
	var effects handlerEffects

	// Match as Execute does, but never attach its public resolver or transport.
	if trigger == nil || !trigger.Matches(f.pkg.Manifest) {
		return effects, ErrFailed
	}

	s := sandbox{Invocation: Invocation{
		Manifest: f.pkg.Manifest, Trigger: trigger, Settings: f.settings, Server: f.server,
	}}
	if f.allowGet {
		s.Get = func(key string) ([]byte, error) { return f.storage[key], nil }
	}

	if f.allowPut {
		s.Put = func(key string, value []byte) error {
			f.storage[key] = bytes.Clone(value)

			return nil
		}
	}

	if f.allowNotify {
		s.Notify = func(n plugins.Notice) { effects.notices = append(effects.notices, n) }
	}

	if f.reply.host != "" {
		s.BeforeSend = func() error { return nil }
	}

	s.network = effects.offlineNetwork(f.reply)
	err := s.run(ctx, f.pkg.Module, true)

	return effects, err
}

func (e *handlerEffects) offlineNetwork(reply fixtureReply) outboundNetwork {
	return outboundNetwork{
		lookup: func(_ context.Context, network, host string) ([]netip.Addr, error) {
			e.lookups = append(e.lookups, host)
			if network != "ip" || reply.host == "" || host != reply.host+"." {
				return nil, ErrFailed
			}

			// Pass the production public-address check. No socket is opened.
			return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
		},
		send: func(req *http.Request, _ []netip.Addr) (*http.Response, error) {
			if reply.host == "" || req.URL.Hostname() != reply.host {
				return nil, ErrFailed
			}

			record := fixtureRequest{method: req.Method, url: req.URL.String(), header: req.Header.Clone()}
			if req.Body != nil {
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}

				record.body = body
			}

			e.requests = append(e.requests, record)

			return &http.Response{StatusCode: reply.status, Body: http.NoBody}, nil
		},
	}
}

func fixtureArchive(t *testing.T, wasm []byte) []byte {
	t.Helper()

	const manifest = `{
		"schema":1, "api_version":1, "id":"test.handler", "version":"1.0.0", "name":"Test",
		"permissions":["events.power","http","storage","notifications.send"],
		"network":{"hosts":["api.example.com"]}
	}`

	var archive bytes.Buffer

	w := zip.NewWriter(&archive)
	if err := w.AddFS(fstest.MapFS{
		"manifest.json": {Data: []byte(manifest)},
		"plugin.wasm":   {Data: wasm},
	}); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return archive.Bytes()
}

func TestHandlerFixtureOffline(t *testing.T) {
	// A permitted POST, even if the guest ignores its result and returns OK.
	wasm := httpGuest(httpPost, guestURL, "hello", nil, 0, 0x1a, 0x41, 0)

	f, err := parseHandler(t.Context(), fixtureArchive(t, wasm))
	if err != nil {
		t.Fatal(err)
	}

	trigger := runtimeInvocation().Trigger

	effects, err := f.run(t.Context(), trigger)
	if !errors.Is(err, ErrFailed) || len(effects.lookups) != 0 || len(effects.requests) != 0 {
		t.Fatalf("default HTTP: %+v, err %v", effects, err)
	}

	f.reply = fixtureReply{host: "api.example.com", status: http.StatusOK}

	effects, err = f.run(t.Context(), trigger)
	if err != nil || len(effects.lookups) != 1 || effects.lookups[0] != "api.example.com." || len(effects.requests) != 1 {
		t.Fatalf("simulated HTTP: %+v, err %v", effects, err)
	}

	req := effects.requests[0]
	if req.method != http.MethodPost || req.url != guestURL || string(req.body) != "hello" {
		t.Fatalf("unexpected request: %+v", req)
	}

	f.reply.host = "elsewhere.example.com"

	effects, err = f.run(t.Context(), trigger)
	if !errors.Is(err, ErrRetry) || len(effects.lookups) != 1 || len(effects.requests) != 0 {
		t.Fatalf("unexpected host: %+v, err %v", effects, err)
	}
}

func TestHandlerFixtureAdmission(t *testing.T) {
	wasm := testGuest{imports: []string{"server_start"}, code: []byte{0x41, 0}}.module()
	if _, err := parseHandler(t.Context(), fixtureArchive(t, wasm)); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatalf("ungranted server import: %v", err)
	}
}

func TestHandlerFixtureCallbackRestrictions(t *testing.T) {
	// The manifest grants all three operations. Each guest returns success
	// only if its host call succeeds, except notify whose result is ignored.
	for _, tc := range []struct {
		name string
		code []byte
	}{
		{"read", []byte{ // read("storage.k") != 1
			0x41, 0, 0x41, 9, 0x41, 16, 0x41, 1, 0x10, 0, 0x41, 1, 0x47,
		}},
		{"put", []byte{ // put("k", "Ready")
			0x41, 8, 0x41, 1, 0x41, 9, 0x41, 5, 0x10, 0,
		}},
		{"notify", []byte{ // notify("Ready", "Ready"); return 0
			0x41, 9, 0x41, 5, 0x41, 9, 0x41, 5, 0x10, 0, 0x1a, 0x41, 0,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := testGuest{imports: []string{tc.name}, data: []byte("storage.kReady"), code: tc.code}

			f, err := parseHandler(t.Context(), fixtureArchive(t, guest.module()))
			if err != nil {
				t.Fatal(err)
			}

			f.storage["k"] = []byte("x")

			trigger := runtimeInvocation().Trigger
			checkDenied := func() {
				t.Helper()

				effects, err := f.run(t.Context(), trigger)
				if !errors.Is(err, ErrFailed) || len(effects.notices) != 0 || string(f.storage["k"]) != "x" {
					t.Fatalf("denied call: notices %v, storage %q, err %v", effects.notices, f.storage, err)
				}
			}
			checkDenied()

			// Other callbacks must not enable this one.
			f.allowGet, f.allowPut, f.allowNotify = tc.name != "read", tc.name != "put", tc.name != "notify"

			checkDenied()

			f.allowGet, f.allowPut, f.allowNotify = tc.name == "read", tc.name == "put", tc.name == "notify"
			if _, err := f.run(t.Context(), trigger); err != nil {
				t.Fatalf("allowed call: %v", err)
			}
		})
	}
}

func TestHandlerFixtureCapabilities(t *testing.T) {
	guest := testGuest{
		imports: []string{"read", "notify", "put"},
		data:    []byte("storage.kReady"),
		code: []byte{
			// notify("Ready", read("storage.k"))
			0x41, 9, 0x41, 5, 0x41, 16,
			0x41, 0, 0x41, 9, 0x41, 16, 0x41, 5, 0x10, 0, 0x10, 1, 0x1a,
			// put("k", "Ready"), then corrupt the guest buffer before returning.
			0x41, 8, 0x41, 1, 0x41, 9, 0x41, 5, 0x10, 2,
			0x41, 9, 0x41, 0, 0x3a, 0, 0,
		},
	}

	f, err := parseHandler(t.Context(), fixtureArchive(t, guest.module()))
	if err != nil {
		t.Fatal(err)
	}

	f.allowGet, f.allowPut, f.allowNotify = true, true, true
	f.storage["k"] = []byte("prior")

	for _, trigger := range []plugins.Trigger{nil, &plugins.ActionTrigger{ActionID: "unknown"}} {
		effects, err := f.run(t.Context(), trigger)
		if !errors.Is(err, ErrFailed) || len(effects.notices) != 0 || string(f.storage["k"]) != "prior" {
			t.Fatalf("unmatched trigger: notices %v, storage %q, err %v", effects.notices, f.storage, err)
		}
	}

	// Only storage persists. The notice list and guest memory start fresh.
	for _, body := range []string{"prior", "Ready"} {
		want := plugins.Notice{Title: "Ready", Body: body}

		effects, err := f.run(t.Context(), runtimeInvocation().Trigger)
		if err != nil || len(effects.notices) != 1 || effects.notices[0] != want || string(f.storage["k"]) != "Ready" {
			t.Fatalf("want %v, notices %v, storage %q, err %v", want, effects.notices, f.storage, err)
		}
	}
}
