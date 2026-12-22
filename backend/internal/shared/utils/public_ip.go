package utils

import "net/netip"

// IsPublicIP excludes non-public destinations for publisher and plugin requests.
func IsPublicIP(ip netip.Addr) bool {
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
