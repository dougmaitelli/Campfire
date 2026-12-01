package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"campfire/internal/shared/validation"
)

const maxEmberBytes = 1 << 20

// FetchEmberURL retrieves and validates a public HTTPS definition without saving it.
func FetchEmberURL(ctx context.Context, address string, options ImportOptions) (EmberPreview, error) {
	transport := &http.Transport{
		DialContext:           dialPublic,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(r *http.Request, previous []*http.Request) error {
			if len(previous) >= 5 {
				return validation.Detail(ErrInvalidEmber, "too many URL redirects")
			}

			return validateEmberURL(r.URL)
		},
	}

	return fetchEmberURL(ctx, address, client, options)
}

func fetchEmberURL(ctx context.Context, address string, client *http.Client, options ImportOptions) (EmberPreview, error) {
	target, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "invalid definition URL")
	}

	if err := validateEmberURL(target); err != nil {
		return EmberPreview{}, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "invalid definition URL")
	}

	request.Header.Set("Accept", "application/json, application/yaml, text/yaml, text/plain")

	response, err := client.Do(request)
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "unable to fetch definition URL")
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "definition URL returned HTTP %d", response.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxEmberBytes+1))
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "unable to read definition")
	}

	if len(data) > maxEmberBytes {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "definitions must be at most 1 MiB")
	}

	options.SourceURL = target.String()

	return PreviewEmber(data, options), nil
}

func validateEmberURL(target *url.URL) error {
	if target.Scheme != "https" || target.Hostname() == "" || target.User != nil || target.Fragment != "" {
		return validation.Detail(ErrInvalidEmber, "use a public HTTPS URL without credentials or a fragment")
	}

	if ip, err := netip.ParseAddr(target.Hostname()); err == nil && !publicAddress(ip) {
		return validation.Detail(ErrInvalidEmber, "URL must point to a public address")
	}

	return nil
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}

	for _, prefix := range []string{"100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "fec0::/10"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}

	return true
}

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}

	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}

	for _, ip := range addresses {
		if !publicAddress(ip) {
			return nil, fmt.Errorf("definition URL resolved to a non-public address")
		}
	}

	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, ip := range addresses {
		connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return connection, nil
		}
	}

	return nil, fmt.Errorf("unable to connect to definition host")
}
