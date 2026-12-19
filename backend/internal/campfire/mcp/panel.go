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
	"strconv"
)

const maxPanelResponse = 1 << 20

// panelAPI dispatches fixed API operations in-process using the authenticated
// caller's context. No loopback listener or forwarded credentials are needed.
type panelAPI struct {
	routes http.Handler
}

// Only capture the expected JSON result. In particular, a server creation
// receipt uses Location, never the full configuration (which contains secrets).
type panelResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
	large  bool
	skip   bool
}

func (w *panelResponse) Header() http.Header { return w.header }

func (w *panelResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *panelResponse) Write(data []byte) (int, error) {
	w.WriteHeader(http.StatusOK)

	if w.skip || w.status >= http.StatusBadRequest || w.large {
		return len(data), nil
	}

	if len(data) > maxPanelResponse-w.body.Len() {
		w.large = true
		return len(data), nil
	}

	return w.body.Write(data)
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
	case http.StatusForbidden:
		msg = "forbidden: insufficient panel permissions"
	case http.StatusNotFound:
		msg = "panel resource not found"
	case http.StatusConflict:
		msg = "conflict with current panel state"
	}

	return &panelError{status: status, message: msg, unknown: write && (status < 400 || status >= 500)}
}

func contextError(err error, write bool) error {
	e := &panelError{message: "panel request failed", unknown: write}

	switch {
	case errors.Is(err, context.Canceled):
		e.message, e.cause = "panel request canceled", context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		e.message, e.cause = "panel request timed out", context.DeadlineExceeded
	}

	return e
}

func (p *panelAPI) send(ctx context.Context, method, path string, query url.Values, input, output any, expected int) (http.Header, error) {
	u := url.URL{Path: path, RawQuery: query.Encode()}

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

	req.Header.Set("Accept", "application/json")

	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if err := ctx.Err(); err != nil {
		return nil, contextError(err, false)
	}

	write := method == http.MethodPost
	resp := &panelResponse{header: make(http.Header), skip: output == nil}

	if dispatched, ok := ctx.Value(dispatchKey{}).(*bool); ok && write {
		*dispatched = true
	}

	p.routes.ServeHTTP(resp, req)

	if err := context.Cause(ctx); err != nil {
		return nil, contextError(err, write)
	}

	if resp.status != expected {
		return nil, statusError(resp.status, write)
	}

	if output == nil {
		return resp.header, nil
	}

	if resp.large {
		return nil, &panelError{status: expected, message: "panel response too large", unknown: write}
	}

	data := bytes.Trim(resp.body.Bytes(), " \t\r\n")
	if bytes.Equal(data, []byte("null")) || json.Unmarshal(data, output) != nil {
		return nil, &panelError{status: expected, message: "invalid panel response", unknown: write}
	}

	return resp.header, nil
}

func (p *panelAPI) request(ctx context.Context, method, path string, query url.Values, input, output any, expected int) error {
	_, err := p.send(ctx, method, path, query, input, output, expected)

	return err
}
