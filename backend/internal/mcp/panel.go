// Package mcp exposes Campfire panel operations as Model Context Protocol tools.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxPanelResponse = 1 << 20

var bearerToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// Panel is a client bound to one authenticated HTTPS panel origin.
type Panel struct {
	origin url.URL
	token  string
	client *http.Client
}

// NewPanel validates the origin and credential without contacting the panel.
func NewPanel(rawURL, token string) (*Panel, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(rawURL, "?#") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("panel URL must be an HTTPS origin without credentials, query or fragment")
	}

	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("invalid panel port")
		}
	}

	if !bearerToken.MatchString(token) {
		return nil, errors.New("missing or invalid panel bearer token")
	}

	return &Panel{origin: *u, token: token, client: &http.Client{
		Timeout: 40 * time.Second, // Allow the panel's 30-second lifecycle dispatch to finish first.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

// panelError contains only locally authored text and the numeric HTTP status.
type panelError struct {
	status  int
	message string
	unknown bool
	cause   error // only context.Canceled or context.DeadlineExceeded
}

func (e *panelError) Unwrap() error { return e.cause }

func (e *panelError) Error() string {
	msg := e.message

	if e.status != 0 {
		msg += " (HTTP " + strconv.Itoa(e.status) + ")"
	}

	if e.unknown {
		msg += "; outcome unknown: inspect the related resource and activity before trying again"
	}

	return msg
}

func statusError(status int, write bool) error {
	msg := "unexpected panel response"

	switch status {
	case http.StatusUnauthorized:
		msg = "unauthorized: check panel token"
	case http.StatusForbidden:
		msg = "forbidden: insufficient panel permissions"
	case http.StatusNotFound:
		msg = "panel resource not found"
	case http.StatusConflict:
		msg = "conflict with current panel state"
	case http.StatusTooManyRequests:
		msg = "panel rate limit exceeded"
	}

	return &panelError{status: status, message: msg, unknown: write && (status < 400 || status >= 500 || status == http.StatusRequestTimeout)}
}

func transportError(err error, write bool) error {
	e := &panelError{message: "panel request failed", unknown: write}

	switch {
	case errors.Is(err, context.Canceled):
		e.message, e.cause = "panel request canceled", context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		e.message, e.cause = "panel request timed out", context.DeadlineExceeded
	}

	return e
}

// send checks the status without consuming the response. The caller owns its body.
func (p *Panel) send(ctx context.Context, method, path string, query url.Values, input any, expected int) (*http.Response, error) {
	u := p.origin
	u.Path, u.RawPath, u.RawQuery = path, "", query.Encode()

	var body io.Reader

	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return nil, errors.New("invalid panel request payload")
		}

		body = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, errors.New("invalid panel request")
	}

	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Accept", "application/json")

	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if err := ctx.Err(); err != nil {
		return nil, transportError(err, false)
	}

	write := method == http.MethodPost
	if write {
		// Do not let net/http recreate the body for a transport-level replay.
		req.GetBody = nil
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, transportError(err, write)
	}

	if resp.StatusCode != expected {
		_ = resp.Body.Close()
		return nil, statusError(resp.StatusCode, write)
	}

	return resp, nil
}

func (p *Panel) request(ctx context.Context, method, path string, query url.Values, input, output any, expected int) error {
	resp, err := p.send(ctx, method, path, query, input, expected)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	write := method == http.MethodPost

	if resp.ContentLength > maxPanelResponse {
		return &panelError{status: expected, message: "panel response too large", unknown: write}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPanelResponse+1))
	if err != nil {
		return transportError(err, write)
	}

	if len(data) > maxPanelResponse {
		return &panelError{status: expected, message: "panel response too large", unknown: write}
	}

	data = bytes.Trim(data, " \t\r\n")
	if bytes.Equal(data, []byte("null")) || json.Unmarshal(data, output) != nil {
		return &panelError{status: expected, message: "invalid panel response", unknown: write}
	}

	return nil
}
