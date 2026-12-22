package plugins

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

var (
	pluginID    = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)
	manifestKey = regexp.MustCompile(`^[a-z0-9._-]+$`)
	settingKey  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	release     = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$`)
)

// Newer compares validated numeric releases without lexical ordering of digits.
func (m Manifest) Newer(previous Manifest) bool {
	if m.ID != previous.ID || !release.MatchString(m.Version) || !release.MatchString(previous.Version) {
		return false
	}

	return slices.CompareFunc(strings.Split(m.Version, "."), strings.Split(previous.Version, "."), func(a, b string) int {
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)

		return x - y
	}) > 0
}

func validNetworkHost(host string) bool {
	_, err := netip.ParseAddr(host)
	return err != nil && utils.IsValidHostname(host) && strings.Contains(host, ".") && !strings.HasSuffix(host, ".") && !strings.HasSuffix(host, ".localhost") && host == strings.ToLower(host)
}

// Allows requires an exact, valid DNS name in the approved host list.
func (n Network) Allows(host string) bool {
	return validNetworkHost(host) && slices.Contains(n.Hosts, host)
}

func displayText(value string, maximum int) bool {
	return len(value) <= maximum && utf8.ValidString(value) && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) < 0
}

// ValidUpdateURL checks a publisher URL or redirect, not a guest network grant.
// Callers must also validate resolved addresses before connecting.
func ValidUpdateURL(address string) bool {
	if !displayText(address, 2048) || strings.IndexFunc(address, unicode.IsSpace) >= 0 || strings.ContainsAny(address, `#\`) {
		return false
	}

	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}

	host := u.Hostname()

	return validNetworkHost(host) && (u.Host == host || u.Host == host+":443")
}

// Valid checks the complete permission set, not just the imports in use today.
func (m Manifest) Valid() bool {
	if m.Schema != 1 || m.APIVersion != 1 || len(m.ID) > 128 || !pluginID.MatchString(m.ID) || !release.MatchString(m.Version) ||
		strings.TrimSpace(m.Name) == "" || !displayText(m.Name, 128) || !displayText(m.Description, 1024) || !displayText(m.Author, 128) || len(m.Settings) > 32 {
		return false
	}

	if m.UpdateURL != "" && !ValidUpdateURL(m.UpdateURL) {
		return false
	}

	if !m.validActions() || !m.validPages() || !m.validPermissions() {
		return false
	}

	hosts := m.Network.Hosts
	if len(hosts) > 16 || m.Allows(PermissionHTTP) != (len(hosts) > 0) {
		return false
	}

	for i, host := range hosts {
		if !validNetworkHost(host) || slices.Contains(hosts[:i], host) {
			return false
		}
	}

	seen := make(map[string]bool, len(m.Settings))
	for _, field := range m.Settings {
		if !settingKey.MatchString(field.Key) || seen[field.Key] || !displayText(field.Label, 128) || !displayText(field.Description, 512) {
			return false
		}

		seen[field.Key] = true

		switch field.Type {
		case "string", "secret", "boolean", "integer":
		default:
			return false
		}
	}

	return true
}

func (m Manifest) validPermissions() bool {
	hasTrigger := len(m.Actions) != 0

	for i, permission := range m.Permissions {
		if slices.Contains(m.Permissions[:i], permission) {
			return false
		}

		switch permission {
		case PermissionPages, PermissionHTTP, PermissionStorage, PermissionNotificationsSend, PermissionServerPower, PermissionServerBackup,
			PermissionServerRead, PermissionServerMetrics, PermissionServerGameState, PermissionServerSettings:
			continue
		}

		if !isEventPermission(permission) {
			return false
		}

		hasTrigger = true
	}

	if !hasTrigger && !m.validPageOnlyAccess() {
		return false
	}

	if serverevents.ValidateSubscriptions(m.Subscriptions) != nil {
		return false
	}

	for _, sub := range m.Subscriptions {
		if !m.Allows(eventPermissions[sub.Category]) {
			return false
		}

		// Stored integration bindings allow older identifiers. New plugin
		// filters must be able to match the names accepted by Event.Validate.
		for _, rule := range sub.Rules {
			if rule.Type != "" && !model.ValidGameEventType(rule.Type) {
				return false
			}

			for field := range rule.Fields {
				if !model.ValidGameEventType(field) {
					return false
				}
			}
		}
	}

	return true
}

// Accepts checks one nonempty value. Enabled plugins require complete settings.
func (s Setting) Accepts(value string) bool {
	if len(value) > 4096 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) || strings.TrimSpace(value) == "" {
		return false
	}

	switch s.Type {
	case "string", "secret":
		return true
	case "boolean":
		return value == "true" || value == "false"
	case "integer":
		_, err := strconv.ParseInt(value, 10, 64)
		return err == nil
	}

	return false
}
