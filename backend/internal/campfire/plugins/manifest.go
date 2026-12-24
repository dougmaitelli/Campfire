package plugins

import (
	"errors"
	"fmt"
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
	pluginID      = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)
	manifestKey   = regexp.MustCompile(`^[a-z0-9._-]+$`)
	settingKey    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	issuerSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	release       = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$`)
)

func validPluginID(id string) bool { return len(id) <= 128 && pluginID.MatchString(id) }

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

// Compare the original bytes without URL normalization. Only unreserved path
// segments are allowed, so discovery cannot change the issuer by decoding it.
func validAuthIssuer(issuer string) bool {
	const maxIssuerBytes = 2048 - len("/.well-known/openid-configuration")

	rest, ok := strings.CutPrefix(issuer, "https://")
	if !ok || len(issuer) > maxIssuerBytes {
		return false
	}

	host, path, hasPath := strings.Cut(rest, "/")
	// A letter-leading final label also rules out abbreviated and hex IPs.
	if !validNetworkHost(host) || host[strings.LastIndexByte(host, '.')+1] < 'a' {
		return false
	}

	// ASCII hostname checks alone cannot validate IDNA labels for browsers.
	for label := range strings.SplitSeq(host, ".") {
		if strings.HasPrefix(label, "xn--") {
			return false
		}
	}

	if hasPath {
		for segment := range strings.SplitSeq(path, "/") {
			if segment == "." || segment == ".." || !issuerSegment.MatchString(segment) {
				return false
			}
		}
	}

	return true
}

// Valid checks the complete permission set, not just the imports in use today.
func (m Manifest) Valid() bool {
	return m.validate() == nil
}

// Diagnostics use only fixed field names and array indices, never guest data.
func (m Manifest) validate() error {
	switch {
	case m.Schema != 1:
		return errors.New("manifest.json.schema: use schema 1")
	case m.APIVersion != 1:
		return errors.New("manifest.json.api_version: use API version 1")
	case !validPluginID(m.ID):
		return errors.New("manifest.json.id: use a lowercase dotted ID of at most 128 bytes")
	case !release.MatchString(m.Version):
		return errors.New("manifest.json.version: use three decimal numbers separated by dots without leading zeros")
	case strings.TrimSpace(m.Name) == "" || !displayText(m.Name, 128):
		return errors.New("manifest.json.name: provide nonblank display text of at most 128 bytes")
	case !displayText(m.Description, 1024):
		return errors.New("manifest.json.description: use display text of at most 1024 bytes")
	case !displayText(m.Author, 128):
		return errors.New("manifest.json.author: use display text of at most 128 bytes")
	case len(m.Settings) > 32:
		return errors.New("manifest.json.settings: declare at most 32 settings")
	case m.UpdateURL != "" && !ValidUpdateURL(m.UpdateURL):
		return errors.New("manifest.json.update_url: use an HTTPS URL with a lowercase DNS host, no credentials or fragment and only port 443")
	case !m.validActions():
		return errors.New("manifest.json.actions: check action IDs, display text, triggers and suggested schedules")
	case !m.validPages():
		return errors.New("manifest.json.pages: check ui.pages permission, page IDs, names, locations and HTML entries")
	case m.Allows(PermissionAuthProvider) != (m.AuthProvider != nil):
		return errors.New("manifest.json.auth_provider: declare a provider exactly when requesting auth.provider")
	case m.AuthProvider != nil && !validAuthIssuer(m.AuthProvider.Issuer):
		return errors.New("manifest.json.auth_provider.issuer: use canonical HTTPS with a lowercase DNS host and optional unescaped path without a trailing slash")
	}

	if err := m.validatePermissions(); err != nil {
		return err
	}

	hosts := m.Network.Hosts
	if len(hosts) > 16 {
		return errors.New("manifest.json.network.hosts: declare at most 16 hosts")
	}

	if m.Allows(PermissionHTTP) != (len(hosts) > 0) {
		if len(hosts) == 0 {
			return errors.New("manifest.json.network.hosts: list at least one host or remove the http permission")
		}

		return errors.New("manifest.json.network.hosts: remove hosts or request the http permission")
	}

	for i, host := range hosts {
		if !validNetworkHost(host) {
			return fmt.Errorf("manifest.json.network.hosts[%d]: use an exact lowercase DNS host, not an IP, wildcard or localhost", i)
		}

		if slices.Contains(hosts[:i], host) {
			return fmt.Errorf("manifest.json.network.hosts[%d]: remove duplicate host", i)
		}
	}

	seen := make(map[string]bool, len(m.Settings))
	for i, field := range m.Settings {
		switch {
		case !settingKey.MatchString(field.Key) || seen[field.Key]:
			return fmt.Errorf("manifest.json.settings[%d].key: use a unique lowercase setting key of at most 64 bytes", i)
		case !displayText(field.Label, 128):
			return fmt.Errorf("manifest.json.settings[%d].label: use display text of at most 128 bytes", i)
		case !displayText(field.Description, 512):
			return fmt.Errorf("manifest.json.settings[%d].description: use display text of at most 512 bytes", i)
		}

		seen[field.Key] = true

		switch field.Type {
		case "string", "secret", "boolean", "integer":
		default:
			return fmt.Errorf("manifest.json.settings[%d].type: use string, secret, boolean or integer", i)
		}
	}

	return nil
}

func (m Manifest) validatePermissions() error {
	hasTrigger := len(m.Actions) != 0

	for i, permission := range m.Permissions {
		if slices.Contains(m.Permissions[:i], permission) {
			return fmt.Errorf("manifest.json.permissions[%d]: remove duplicate permission", i)
		}

		switch permission {
		case PermissionAuthProvider, PermissionPages, PermissionHTTP, PermissionStorage, PermissionNotificationsSend, PermissionServerPower, PermissionServerBackup,
			PermissionServerRead, PermissionServerMetrics, PermissionServerGameState, PermissionServerSettings:
			continue
		}

		if !isEventPermission(permission) {
			return fmt.Errorf("manifest.json.permissions[%d]: use a supported permission", i)
		}

		hasTrigger = true
	}

	if !hasTrigger && !m.validDeclarativeAccess() {
		return errors.New("manifest.json.permissions: declare an event or action, or use only page or auth provider capabilities without settings")
	}

	if serverevents.ValidateSubscriptions(m.Subscriptions) != nil {
		return errors.New("manifest.json.subscriptions: check categories, rules and field filters")
	}

	for i, sub := range m.Subscriptions {
		if !m.Allows(eventPermissions[sub.Category]) {
			return fmt.Errorf("manifest.json.subscriptions[%d].category: include the corresponding event permission", i)
		}

		// Stored integration bindings allow older identifiers. New plugin
		// filters must be able to match the names accepted by Event.Validate.
		for j, rule := range sub.Rules {
			if rule.Type != "" && !model.ValidGameEventType(rule.Type) {
				return fmt.Errorf("manifest.json.subscriptions[%d].rules[%d].type: use a valid game event type", i, j)
			}

			for field := range rule.Fields {
				if !model.ValidGameEventType(field) {
					return fmt.Errorf("manifest.json.subscriptions[%d].rules[%d].fields: use valid game event field names", i, j)
				}
			}
		}
	}

	return nil
}

// Without an event or action, no WebAssembly handler can use settings or
// additional capabilities. Each declaration requires its own unique grant.
func (m Manifest) validDeclarativeAccess() bool {
	grants := 0
	if m.AuthProvider != nil {
		grants++
	}

	if len(m.Pages) != 0 {
		grants++
		if slices.ContainsFunc(m.Pages, func(p Page) bool { return p.Location == "server" }) {
			grants += len(m.PageReadPermissions())
		}
	}

	return grants != 0 && len(m.Permissions) == grants && len(m.Settings) == 0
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
