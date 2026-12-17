package runtime

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero/api"
	"golang.org/x/net/http/httpguts"
)

const (
	maxHTTPBytes   = 1 << 20
	maxHeaderBytes = 16 << 10
	maxHeaders     = 32
)

// Method IDs are part of the plugin ABI (plugins/sdk/campfire.h).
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

// header stages application headers for the invocation's single request.
// A rejected header must not silently turn an authenticated request into an
// unauthenticated one, even if the guest ignores the return code.
func (s *sandbox) header(ctx context.Context, mod api.Module, namePtr, nameLen, valuePtr, valueLen uint32) int32 {
	if s.attempted || s.sendErr != nil {
		return -1
	}

	s.sendErr = ErrFailed
	if ctx.Err() != nil || len(s.headers) >= maxHeaders || uint64(s.headerBytes)+uint64(nameLen)+uint64(valueLen) > maxHeaderBytes {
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
	s.headerBytes += nameLen + valueLen
	s.sendErr = nil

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
	if s.attempted || s.sendErr != nil {
		return -1
	}

	s.attempted = true

	s.sendErr = ErrFailed
	if ctx.Err() != nil || s.BeforeSend == nil || urlLen > 8192 || bodyLen > maxHTTPBytes {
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
	}

	// Resolve an absolute DNS name once. Reject mixed answers rather than
	// leaving an alternate path to a private network on connection failure.
	ips, err := s.network.lookup(ctx, "ip", host+".")
	if err != nil || len(ips) == 0 {
		s.sendErr = ErrRetry
		return -1
	}

	for _, ip := range ips {
		if !publicIP(ip) {
			return -1
		}
	}

	if ctx.Err() != nil || s.BeforeSend() != nil {
		return -1
	}

	s.sendErr = ErrUncertain

	res, err := s.network.send(req, ips)
	if err != nil {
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
		s.sendErr = ErrRetry
	case status >= 300 && status < 500:
		s.sendErr = ErrFailed
	}

	if res.ContentLength > maxHTTPBytes {
		return -1
	}

	limited := io.LimitReader(res.Body, maxHTTPBytes+1)

	var size uint32

	if len(out) == 0 {
		n, err := io.Copy(io.Discard, limited)
		if err != nil || n > maxHTTPBytes {
			return -1
		}

		size = uint32(n)
	} else {
		data, err := io.ReadAll(limited)
		if err != nil || len(data) > maxHTTPBytes {
			return -1
		}

		size = uint32(readBytes(out, data))
	}

	if outLen != nil {
		binary.LittleEndian.PutUint32(outLen, size)
	}

	if status >= 200 && status < 300 {
		s.sendErr = nil
	}

	return int32(status)
}

// RoundTrip, not Client.Do: no redirect processing, ambient proxy, cookies or
// shared connections. TLS still authenticates the approved hostname, while the
// dialer sees exclusively the literal addresses checked before BeforeSend.
func sendPinned(req *http.Request, ips []netip.Addr) (*http.Response, error) {
	transport := &http.Transport{
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 32 << 10,
		TLSHandshakeTimeout:    5 * time.Second,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			var dialer net.Dialer
			for _, ip := range ips {
				conn, err := dialer.DialContext(req.Context(), "tcp", netip.AddrPortFrom(ip, 443).String())
				if err == nil {
					return conn, nil
				}
			}

			return nil, ErrFailed
		},
	}

	return transport.RoundTrip(req)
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
