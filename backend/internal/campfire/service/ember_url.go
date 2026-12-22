package service

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"campfire/internal/shared/utils"
	"campfire/internal/shared/validation"
)

const maxEmberBytes = 1 << 20

// FetchEmberURL retrieves and validates a public HTTPS definition without saving it.
func FetchEmberURL(ctx context.Context, address string, options ImportOptions) (EmberPreview, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	transport := &http.Transport{
		DialContext:           dialPublic(ctx),
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(r *http.Request, previous []*http.Request) error {
			if len(previous) >= 5 {
				return validation.Detail(ErrInvalidEmber, "ember.url.redirect_limit")
			}

			return validateEmberURL(r.URL)
		},
	}

	return fetchEmberURL(ctx, address, client, options)
}

func fetchEmberURL(ctx context.Context, address string, client *http.Client, options ImportOptions) (EmberPreview, error) {
	target, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.invalid")
	}

	if err := validateEmberURL(target); err != nil {
		return EmberPreview{}, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.invalid")
	}

	request.Header.Set("Accept", "application/json, application/yaml, text/yaml, text/plain")

	response, err := client.Do(request)
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.fetch_failed")
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.http_status", response.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxEmberBytes+1))
	if err != nil {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.read_failed")
	}

	if len(data) > maxEmberBytes {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.size_limit")
	}

	options.SourceURL = target.String()

	return PreviewEmber(data, options), nil
}

func validateEmberURL(target *url.URL) error {
	if target.Scheme != "https" || target.Hostname() == "" || target.User != nil || target.Fragment != "" {
		return validation.Detail(ErrInvalidEmber, "ember.url.https_required")
	}

	if ip, err := netip.ParseAddr(target.Hostname()); err == nil && !utils.IsPublicIP(ip) {
		return validation.Detail(ErrInvalidEmber, "ember.url.non_public")
	}

	return nil
}
