package service

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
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
				return validation.Failure(ErrInvalidEmber, "ember.url.redirect_limit")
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
		return EmberPreview{}, emberFetchError(err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return EmberPreview{}, validation.Failure(ErrInvalidEmber, "ember.url.http_status", response.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxEmberBytes+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return EmberPreview{}, emberFetchError(err)
		}

		return EmberPreview{}, validation.Failure(ErrInvalidEmber, "ember.url.read_failed")
	}

	if len(data) > maxEmberBytes {
		return EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.url.size_limit")
	}

	options.SourceURL = target.String()

	return PreviewEmber(data, options), nil
}

// Transport errors can include signed URLs, resolver addresses and remote text.
// Only persist known diagnostics, including those wrapped by redirect checks.
func emberFetchError(err error) error {
	if detail, ok := errors.AsType[*validation.Message](err); ok {
		return detail
	}

	if errors.Is(err, context.Canceled) {
		return validation.Failure(ErrInvalidEmber, "ember.url.canceled")
	}

	if errors.Is(err, errNonPublicUpdateAddress) {
		return validation.Failure(ErrInvalidEmber, "ember.url.blocked_address")
	}

	if network, ok := errors.AsType[net.Error](err); ok && network.Timeout() {
		return validation.Failure(ErrInvalidEmber, "ember.url.timeout")
	}

	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return validation.Failure(ErrInvalidEmber, "ember.url.dns_failed")
	}

	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return validation.Failure(ErrInvalidEmber, "ember.url.certificate_failed")
	}

	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return validation.Failure(ErrInvalidEmber, "ember.url.tls_failed")
	}

	if errors.Is(err, syscall.ECONNREFUSED) {
		return validation.Failure(ErrInvalidEmber, "ember.url.refused")
	}

	if op, ok := errors.AsType[*net.OpError](err); ok {
		if op.Op == "remote error" && op.Net == "" {
			return validation.Failure(ErrInvalidEmber, "ember.url.tls_failed")
		}

		return validation.Failure(ErrInvalidEmber, "ember.url.connection_failed")
	}

	return validation.Failure(ErrInvalidEmber, "ember.url.fetch_failed")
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
