// Package panelorigin validates the browser origin and its transport policy.
package panelorigin

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

const (
	defaultHTTPPort  = 80
	defaultHTTPSPort = 443
)

// Origin is the normalized browser origin. Its zero value is local development.
type Origin struct {
	URL       string
	Hostname  string
	HTTPSHost string
	loopback  bool
}

// AllowsMCP keeps bearer tokens off remote plaintext connections.
func (o Origin) AllowsMCP() bool {
	return o.URL == "" || o.HTTPSHost != "" || o.loopback
}

// Parse validates the public URL against the browser listener.
func Parse(listen, publicURL string) (Origin, error) {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return Origin{}, errors.New("admin listener must specify a host and port")
	}

	listenerIP, _ := netip.ParseAddr(host)
	local := host == "localhost" || listenerIP.IsLoopback()

	if publicURL == "" {
		if !local {
			return Origin{}, fmt.Errorf("non-loopback admin access requires --%s with an HTTPS origin or http://PRIVATE-IP:PORT", settings.CampfirePublicURL.FlagName)
		}

		return Origin{}, nil
	}

	parsed, err := url.Parse(publicURL)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.ForceQuery || parsed.RawQuery != "" || strings.Contains(publicURL, "#") || parsed.Opaque != "" || parsed.EscapedPath() != "" && parsed.EscapedPath() != "/" {
		return Origin{}, fmt.Errorf("--%s must be an origin without credentials, path, query or fragment", settings.CampfirePublicURL.FlagName)
	}

	hostname := strings.ToLower(parsed.Hostname())

	ip, err := netip.ParseAddr(hostname)
	if err == nil {
		if ip.IsUnspecified() || ip.Zone() != "" || ip.Is4In6() {
			return Origin{}, fmt.Errorf("--%s must use a reachable hostname or IP address", settings.CampfirePublicURL.FlagName)
		}

		hostname = ip.String()
	}

	loopback := local && (hostname == "localhost" || ip.IsLoopback())

	allowHTTP := parsed.Scheme == "http" && (ip.IsPrivate() || loopback)
	if parsed.Scheme != "https" && !allowHTTP {
		return Origin{}, fmt.Errorf("--%s requires HTTPS except on a private IP address or local loopback", settings.CampfirePublicURL.FlagName)
	}

	// Compare browser origins using canonical IPv6 addresses and default ports.
	authority := hostname
	if ip.Is6() {
		authority = "[" + hostname + "]"
	}

	if parsed.Port() != "" {
		port, err := strconv.ParseUint(parsed.Port(), 10, 16)
		if err != nil || port < limits.MinPort {
			return Origin{}, fmt.Errorf("--%s port must be between %d and %d", settings.CampfirePublicURL.FlagName, limits.MinPort, limits.MaxPort)
		}

		defaultPort := parsed.Scheme == "https" && port == defaultHTTPSPort || parsed.Scheme == "http" && port == defaultHTTPPort
		if !defaultPort {
			authority = net.JoinHostPort(hostname, strconv.FormatUint(port, 10))
		}
	}

	origin := Origin{URL: parsed.Scheme + "://" + authority, Hostname: hostname, loopback: loopback}
	if parsed.Scheme == "https" {
		origin.HTTPSHost = authority
	}

	return origin, nil
}
