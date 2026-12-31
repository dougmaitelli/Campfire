package service

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/utils"
)

var errNonPublicUpdateAddress = errors.New("update URL resolved to a non-public address")

// Each fetch owns its transport. net/http can detach dial cancellation from
// the request, so bind DNS and TCP to the fetch lifetime instead.
func dialPublic(ctx context.Context) func(context.Context, string, string) (net.Conn, error) {
	var dialer net.Dialer

	return func(_ context.Context, network, address string) (net.Conn, error) {
		return connectPublic(ctx, network, address, net.DefaultResolver.LookupNetIP, dialer.DialContext)
	}
}

// Resolve once per connection, reject mixed answers and dial only checked IPs.
// The HTTP transport still authenticates the original hostname with TLS.
func connectPublic(ctx context.Context, network, address string,
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error),
) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}

	if _, err := netip.ParseAddr(host); err != nil && !strings.HasSuffix(host, ".") {
		host += "." // Do not apply the panel host's DNS search domains.
	}

	addresses, err := lookup(ctx, "ip", host)
	if err != nil {
		return nil, err
	}

	for _, ip := range addresses {
		if !utils.IsPublicIP(ip) {
			return nil, errNonPublicUpdateAddress
		}
	}

	// Share the remaining budget, including any time saved by fast refusals.
	deadline, _ := ctx.Deadline()

	for i, ip := range addresses {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		target := net.JoinHostPort(ip.String(), port)

		remaining := len(addresses) - i
		if remaining == 1 {
			return dial(ctx, network, target)
		}

		attempt, stop := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
		connection, err := dial(attempt, network, target)

		stop()

		if err == nil {
			return connection, nil
		}
	}

	return nil, &net.DNSError{Name: host, Err: "no addresses for update host", IsNotFound: true}
}

func fetchPluginUpdate(ctx context.Context, address string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	return downloadPluginPackage(ctx, address, publicTransport(ctx))
}

func publicTransport(ctx context.Context) *http.Transport {
	return &http.Transport{
		DialContext:            dialPublic(ctx),
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableKeepAlives:      true,
		DisableCompression:     true,
	}
}

func downloadPluginPackage(ctx context.Context, address string, transport http.RoundTripper) ([]byte, error) {
	if !plugins.ValidUpdateURL(address) {
		return nil, plugins.ErrInvalid
	}

	client := http.Client{
		Transport: transport, Timeout: 15 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !plugins.ValidUpdateURL(r.URL.String()) {
				return plugins.ErrInvalid
			}

			r.Header.Del("Referer")

			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/zip, application/octet-stream")

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK || res.ContentLength > plugins.MaxPackageBytes {
		return nil, plugins.ErrInvalid
	}

	var body bytes.Buffer
	if res.ContentLength > 0 {
		body.Grow(int(res.ContentLength) + bytes.MinRead)
	}

	if _, err := body.ReadFrom(io.LimitReader(res.Body, plugins.MaxPackageBytes+1)); err != nil {
		return nil, err
	}

	if body.Len() > plugins.MaxPackageBytes {
		return nil, plugins.ErrInvalid
	}

	return body.Bytes(), nil
}
