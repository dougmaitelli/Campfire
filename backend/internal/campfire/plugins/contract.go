// Package plugins defines the panel-local extension contract. Plugins receive
// projected events and explicit capabilities, never panel or Spark credentials.
package plugins

import (
	"errors"
	"slices"

	"campfire/internal/campfire/integrations"
)

// MaxPackageBytes bounds the upload and the sum of uncompressed members.
const MaxPackageBytes = 16 << 20

// Error classifications never contain guest data, credentials or provider responses.
var (
	ErrInvalid     = errors.New("invalid plugin package or configuration")
	ErrConflict    = errors.New("plugin changed or transition not allowed")
	ErrNotFound    = errors.New("plugin or execution not found")
	ErrUnavailable = errors.New("plugin service unavailable")
)

// Manifest declares the package identity, host requirements and event filters.
type Manifest struct {
	Schema        int                         `json:"schema"`
	ID            string                      `json:"id"`
	Name          string                      `json:"name"`
	Version       string                      `json:"version"`
	Description   string                      `json:"description"`
	Author        string                      `json:"author"`
	APIVersion    int                         `json:"api_version"`
	Permissions   []string                    `json:"permissions"`
	Network       Network                     `json:"network"`
	Settings      []Setting                   `json:"settings,omitempty"`
	Subscriptions []integrations.Subscription `json:"subscriptions,omitempty"`
}

// Network lists exact HTTPS hostnames, not URL prefixes or wildcard domains.
type Network struct {
	Hosts []string `json:"hosts,omitempty"`
}

// Setting describes a single form field and its validation rules.
type Setting struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// Allows checks the declared permission, independently of installation state.
func (m Manifest) Allows(permission string) bool {
	return slices.Contains(m.Permissions, permission)
}

// Host capabilities grant operations, not permission to start an invocation.
const (
	PermissionServerRead = "servers.read"
	PermissionStorage    = "storage"
	PermissionHTTP       = "http"
)

// Installation is private persistence data. Only View may cross the HTTP boundary.
type Installation struct {
	Manifest, PreviousManifest         Manifest
	Digest, PreviousDigest             string
	ModuleDigest, PreviousModuleDigest string
	State, Error                       string
	Settings, Secrets                  map[string]string
	ServerIDs                          []string
	Failures                           int
	UpdatedAt                          int64
	Generation                         string
}

// View projects the installation for administrators without credential references.
type View struct {
	Revision            string            `json:"revision"`
	Manifest            Manifest          `json:"manifest"`
	Digest              string            `json:"digest"`
	State               string            `json:"state"`
	PreviousVersion     string            `json:"previous_version,omitempty"`
	PreviousPermissions []string          `json:"previous_permissions,omitempty"`
	PreviousHosts       []string          `json:"previous_hosts,omitempty"`
	PreviousSettings    []Setting         `json:"previous_settings,omitempty"`
	Error               string            `json:"error,omitempty"`
	Settings            map[string]string `json:"settings"`
	ConfiguredSecrets   []string          `json:"configured_secrets"`
	ServerIDs           []string          `json:"server_ids"`
	Failures            int               `json:"failures"`
	UpdatedAt           int64             `json:"updated_at"`
}

// Config replaces settings and server scope for a reviewed package digest.
type Config struct {
	Digest    string            `json:"digest"`
	Settings  map[string]string `json:"settings"`
	ServerIDs []string          `json:"server_ids"`
}

// Approval binds the administrator's decision to the exact package and grants.
type Approval struct {
	Digest      string   `json:"digest"`
	ServerIDs   []string `json:"server_ids"`
	Permissions []string `json:"permissions"`
	Hosts       []string `json:"hosts"`
}

// Run exposes delivery status without the underlying event or worker lease.
type Run struct {
	Revision  string `json:"revision"`
	ID        int64  `json:"id"`
	ServerID  string `json:"server_id"`
	EventID   string `json:"event_id"`
	Type      string `json:"type"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	Attempts  int    `json:"attempts"`
	CanRetry  bool   `json:"can_retry"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Trigger binds one attempt's input to its authorization and guest projection.
// Only the plugins package defines the keys a trigger can expose.
type Trigger interface {
	ServerID() string
	Matches(Manifest) bool
	// ReadInput returns the full size of an allowed field and copies it only
	// when it fits. Unknown or unavailable fields return false.
	ReadInput(key string, out []byte) (int, bool)
}

// Work ties a claimed run to a single attempt and installation generation.
type Work struct {
	Run
	PluginID, Generation, Lease string
	Trigger                     Trigger
}

// AuthorizedBy rechecks the claim against the current installation before
// reading settings or binding any host capabilities.
func (w Work) AuthorizedBy(item Installation) bool {
	return item.State == "enabled" && item.Manifest.ID == w.PluginID && item.Generation == w.Generation &&
		w.Trigger != nil && w.Trigger.ServerID() == w.ServerID && slices.Contains(item.ServerIDs, w.ServerID) &&
		w.Trigger.Matches(item.Manifest)
}
