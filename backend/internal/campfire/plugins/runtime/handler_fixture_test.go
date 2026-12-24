//go:build pluginsdk

package runtime

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/netip"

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
