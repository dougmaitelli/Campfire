package runtime

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero/api"
	"golang.org/x/net/http/httpguts"
)

const (
	maxRequests    = 5
	maxHTTPBytes   = 1 << 20
	maxHeaderBytes = 16 << 10
	maxHeaders     = 32
)

// Method IDs are part of WebAssembly API v1.
const (
	httpGet  = 1
	httpPost = 2
	httpPut  = 3
)

type outboundNetwork struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	send   func(*http.Request, []netip.Addr) (*http.Response, error)
}

func publicNetwork() outboundNetwork {
	return outboundNetwork{lookup: net.DefaultResolver.LookupNetIP, send: sendPinned}
}

// header stages application headers for the next request only.
// A rejected header must not silently turn an authenticated request into an
// unauthenticated one, even if the guest ignores the return code.
func (s *sandbox) header(ctx context.Context, mod api.Module, namePtr, nameLen, valuePtr, valueLen uint32) int32 {
	if s.hostErr != nil {
		return -1
	}

	s.hostErr = ErrFailed
	if ctx.Err() != nil || s.requests >= maxRequests || s.headerCount >= maxHeaders || uint64(s.headerBytes)+uint64(nameLen)+uint64(valueLen) > maxHeaderBytes {
		return -1
	}

	mem := mod.Memory()

	rawName, ok := mem.Read(namePtr, nameLen)
	if !ok || !httpguts.ValidHeaderFieldName(string(rawName)) {
		return -1
	}

	rawValue, ok := mem.Read(valuePtr, valueLen)
	if !ok || !utf8.Valid(rawValue) || !httpguts.ValidHeaderFieldValue(string(rawValue)) {
		return -1
	}

	name := http.CanonicalHeaderKey(string(rawName))

	value := string(rawValue)
	if s.headers[name] != nil || !allowedHeader(name, value) {
		return -1
	}

	if s.headers == nil {
		s.headers = make(http.Header)
	}

	s.headers.Set(name, value)
	s.headerCount++
	s.headerBytes += nameLen + valueLen
	s.hostErr = nil

	return 0
}

// Transport framing, routing and method selection belong to the host.
// Disallow underscores because intermediaries may treat them as hyphens.
func allowedHeader(name, value string) bool {
	if strings.Contains(name, "_") || strings.HasPrefix(name, "Proxy-") || strings.HasPrefix(name, "X-Forwarded-") {
		return false
	}

	switch name {
	case "Host", "Content-Length", "Connection", "Transfer-Encoding", "Keep-Alive", "Te", "Trailer",
		"Upgrade", "Http2-Settings", "Expect", "Forwarded", "Via", "X-Real-Ip",
		"X-Http-Method", "X-Http-Method-Override", "X-Method-Override":
		return false
	case "Content-Type":
		mediaType, _, err := mime.ParseMediaType(value)
		return err == nil && strings.Contains(mediaType, "/") && !strings.Contains(mediaType, "*")
	}

	return true
}

func (s *sandbox) http(ctx context.Context, mod api.Module, method, urlPtr, urlLen, bodyPtr, bodyLen, outPtr, outCap, outLenPtr uint32) int32 {
	if s.hostErr != nil {
		return -1
	}

	s.hostErr = ErrFailed
	if ctx.Err() != nil || s.BeforeSend == nil || s.requests >= maxRequests || urlLen > 8192 || bodyLen > maxHTTPBytes-s.requestBytes {
		return -1
	}

	mem := mod.Memory()

	address, ok := mem.Read(urlPtr, urlLen)
	if !ok || !utf8.Valid(address) {
		return -1
	}

	out, ok := mem.Read(outPtr, outCap)
	if !ok {
		return -1
	}

	var outLen []byte
	if outLenPtr != 0 {
		outLen, ok = mem.Read(outLenPtr, 4)
		if !ok {
			return -1
		}
	}

	var (
		verb    string
		payload io.Reader
	)

	switch method {
	case httpGet:
		if bodyLen != 0 {
			return -1
		}

		verb = http.MethodGet
	case httpPost, httpPut:
		body, ok := mem.Read(bodyPtr, bodyLen)
		if !ok {
			return -1
		}

		verb = http.MethodPost
		if method == httpPut {
			verb = http.MethodPut
		}

		// The transport can keep reading after returning. Never give it
		// a view into mutable guest memory.
		payload = bytes.NewReader(bytes.Clone(body))
	default:
		return -1
	}

	req, err := http.NewRequestWithContext(ctx, verb, string(address), payload)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Fragment != "" {
		return -1
	}

	host := req.URL.Hostname()
	if !s.Manifest.Network.Allows(host) ||
		(req.URL.Host != host && req.URL.Host != host+":443") {
		return -1
	}

	if s.headers != nil {
		req.Header = s.headers
		s.headers = nil
	}

	// Resolve an absolute DNS name once. Reject mixed answers rather than
	// leaving an alternate path to a private network on connection failure.
	ips, err := s.network.lookup(ctx, "ip", host+".")
	if err != nil || len(ips) == 0 {
		s.hostErr = ErrRetry
		return -1
	}

	for _, ip := range ips {
		if !publicIP(ip) {
			return -1
		}
	}

	// Recheck authority before every send. Revocation traps the guest and
	// must not turn an earlier successful send into a retryable failure.
	s.hostErr = nil
	if ctx.Err() != nil || s.capabilityFailed(s.BeforeSend()) {
		s.hostErr = ErrFailed
		return -1
	}

	s.requests++
	s.requestBytes += bodyLen

	if method == httpGet {
		s.hostErr = ErrRetry
	} else {
		s.hostErr = ErrUnsafeRetry
	}

	res, err := s.network.send(req, ips)
	if err != nil {
		switch {
		case errors.Is(err, ErrRetry):
			s.hostErr = ErrRetry
		case errors.Is(err, ErrFailed):
			s.hostErr = ErrFailed
		}

		return -1
	}

	defer func() { _ = res.Body.Close() }()

	status := res.StatusCode
	// A 101 response hands control of the connection to the caller. Never
	// read an upgraded stream outside the transport's request deadline.
	if status < 200 {
		return -1
	}

	switch {
	case status == http.StatusTooManyRequests:
		s.hostErr = ErrRetry
	case status >= 300 && status < 400 && method != httpGet:
		// A redirect can follow a committed write (e.g. POST then 303).
		s.hostErr = ErrUnsafeRetry
	case status >= 300 && status < 500:
		s.hostErr = ErrFailed
	case method == httpGet && status < 300:
		// Oversized responses are not transient failures.
		s.hostErr = ErrFailed
	}

	remaining := maxHTTPBytes - s.responseBytes
	if res.ContentLength > remaining {
		return -1
	}

	limited := io.LimitReader(res.Body, remaining+1)

	var (
		size int64
		data []byte
	)

	if len(out) == 0 {
		size, err = io.Copy(io.Discard, limited)
	} else {
		data, err = io.ReadAll(limited)
		size = int64(len(data))
	}

	if size > remaining {
		return -1
	}

	if err != nil {
		if method == httpGet && status < 300 {
			s.hostErr = ErrRetry
		}

		return -1
	}

	if len(out) != 0 {
		readBytes(out, data)
	}

	// Count the whole response even when discarded or too large for guest memory.
	s.responseBytes += size
	if outLen != nil {
		binary.LittleEndian.PutUint32(outLen, uint32(size))
	}

	if status >= 200 && status < 300 {
		s.wrote = s.wrote || method == httpPost || method == httpPut
		s.hostErr = nil
	}

	return int32(status)
}

func sendPinned(req *http.Request, ips []netip.Addr) (*http.Response, error) {
	// Authenticate the approved hostname, not the literal IP used for TCP.
	dialer := tls.Dialer{Config: &tls.Config{ServerName: req.URL.Hostname(), MinVersion: tls.VersionTLS12}}

	return roundTripPinned(req, ips, dialer.DialContext)
}

type dialTLSFunc func(context.Context, string, string) (net.Conn, error)

// RoundTrip, not Client.Do: no redirect processing, ambient proxy, cookies or
// shared connections. Once a TLS connection is handed to the transport, even
// a write error may mean the recipient processed the request.
func roundTripPinned(req *http.Request, ips []netip.Addr, dialTLS dialTLSFunc) (*http.Response, error) {
	var handedOff atomic.Bool

	transport := &http.Transport{
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 32 << 10,
		DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			// The transport can detach its dial from request cancellation.
			conn, err := dialPinned(req.Context(), ips, dialTLS)
			if err == nil {
				handedOff.Store(true)
			}

			return conn, err
		},
	}

	res, err := transport.RoundTrip(req)
	if err == nil {
		return res, nil
	}

	if handedOff.Load() {
		return nil, ErrUnsafeRetry
	}

	if errors.Is(err, ErrFailed) {
		return nil, ErrFailed
	}

	return nil, ErrRetry
}

func dialPinned(ctx context.Context, ips []netip.Addr, dialTLS dialTLSFunc) (net.Conn, error) {
	// The invocation deadline covers both TCP and TLS. Split the remaining
	// time anew after each failure so a fast refusal wastes no budget.
	deadline, bounded := ctx.Deadline()
	if !bounded {
		deadline = time.Now().Add(5 * time.Second)
	}

	for i, ip := range ips {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		var cancel context.CancelFunc

		attempt := ctx
		if remaining := len(ips) - i; remaining > 1 || !bounded {
			attempt, cancel = context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
		}

		conn, err := dialTLS(attempt, "tcp", netip.AddrPortFrom(ip, 443).String())

		if cancel != nil {
			cancel()
		}

		if err == nil {
			return conn, nil
		}

		if _, invalid := errors.AsType[*tls.CertificateVerificationError](err); invalid {
			return nil, ErrFailed
		}
	}

	return nil, ErrRetry
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	// IsGlobalUnicast includes shared, documentation and reserved ranges.
	// Limit IPv6 to allocated global space, excluding transition mechanisms
	// that could otherwise encapsulate private IPv4 destinations.
	if ip.Is6() {
		return netip.MustParsePrefix("2000::/3").Contains(ip) &&
			!netip.MustParsePrefix("2001::/23").Contains(ip) &&
			!netip.MustParsePrefix("2001:db8::/32").Contains(ip) &&
			!netip.MustParsePrefix("2002::/16").Contains(ip) &&
			!netip.MustParsePrefix("3fff::/20").Contains(ip)
	}

	for _, prefix := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "168.63.129.16/32", "192.0.0.0/24",
		"192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4",
	} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}

	return true
}
