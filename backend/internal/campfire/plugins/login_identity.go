package plugins

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// LoginProviderID scopes a subject to its installation, issuer and client.
// A credential rotation or package update must not silently reassign identities.
func (item Installation) LoginProviderID() string {
	m := item.Manifest

	client := item.Settings[AuthClientIDKey]
	if m.AuthProvider == nil || !m.Allows(PermissionAuthProvider) || client == "" || !m.Valid() {
		return ""
	}

	binding := sha256.Sum256([]byte(m.AuthProvider.Issuer + "\x00" + client))

	return fmt.Sprintf("plugin:%s:%x", m.ID, binding)
}

// LoginCallbackPath scopes the redirect and browser binding to one plugin.
func LoginCallbackPath(id string) string {
	if !validPluginID(id) {
		return ""
	}

	return "/api/v1/auth/plugins/" + id + "/callback"
}

// LoginPluginID identifies the installation to read, not authority to use it.
// The complete namespace must still match the live issuer and client.
func LoginPluginID(provider string) string {
	rest, ok := strings.CutPrefix(provider, "plugin:")

	id, _, bound := strings.Cut(rest, ":")
	if !ok || !bound || !validPluginID(id) {
		return ""
	}

	return id
}
