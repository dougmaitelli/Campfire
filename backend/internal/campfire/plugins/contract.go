// Package plugins defines the panel-local extension contract. Plugins receive
// scoped triggers and explicit capabilities, never panel or Spark credentials.
package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/model"
)

// MaxPackageBytes bounds the upload and the sum of uncompressed members.
const MaxPackageBytes = 16 << 20

// Error classifications never contain guest data, credentials or provider responses.
var (
	ErrInvalid     = errors.New("invalid plugin package or configuration")
	ErrScope       = errors.New("selected plugin servers are no longer available")
	ErrConflict    = errors.New("plugin changed or transition not allowed")
	ErrRevision    = fmt.Errorf("stale revision: %w", ErrConflict)
	ErrQueueFull   = errors.New("plugin delivery queue is full")
	ErrManualLimit = errors.New("manual plugin action rate limit reached")
	ErrNotFound    = errors.New("plugin or execution not found")
	ErrUnavailable = errors.New("plugin service unavailable")

	ErrUpdateBusy    = errors.New("plugin update checker busy")
	ErrUpdateTimeout = errors.New("plugin update check timed out")

	ErrStorageCommitUnknown = errors.New("plugin storage write may have committed")
)

// Manifest declares the package identity, host requirements and triggers.
type Manifest struct {
	Schema        int                         `json:"schema"`
	ID            string                      `json:"id"`
	Name          string                      `json:"name"`
	Version       string                      `json:"version"`
	Description   string                      `json:"description"`
	Author        string                      `json:"author"`
	UpdateURL     string                      `json:"update_url,omitempty"`
	APIVersion    int                         `json:"api_version"`
	Permissions   []string                    `json:"permissions"`
	Network       Network                     `json:"network"`
	Settings      []Setting                   `json:"settings,omitempty"`
	Subscriptions []serverevents.Subscription `json:"subscriptions,omitempty"`
	Actions       []Action                    `json:"actions,omitempty"`
	Pages         []Page                      `json:"pages,omitempty"`
	AuthProvider  *AuthProvider               `json:"auth_provider,omitempty"`
}

// AuthProvider declares an OIDC issuer. The plugin name is the login label;
// the operator supplies client credentials separately at installation time.
type AuthProvider struct {
	Issuer string `json:"issuer"`
}

// Reserved host settings are never part of the guest's manifest or input.
const (
	AuthClientIDKey     = "_auth_client_id"
	AuthClientSecretKey = "_auth_client_secret"
)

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
	PermissionServerRead        = "servers.read"
	PermissionServerMetrics     = "servers.metrics"
	PermissionServerGameState   = "servers.game_state"
	PermissionServerSettings    = "servers.settings"
	PermissionServerPower       = "servers.power"
	PermissionServerBackup      = "servers.backup"
	PermissionStorage           = "storage"
	PermissionHTTP              = "http"
	PermissionNotificationsSend = "notifications.send"
	PermissionPages             = "ui.pages"
	PermissionAuthProvider      = "auth.provider"
)

// Installation is private persistence data, including credential references.
type Installation struct {
	Manifest, PreviousManifest         Manifest
	Digest, PreviousDigest             string
	ModuleDigest, PreviousModuleDigest string
	State                              InstallationState
	Error                              string
	Settings, Secrets                  map[string]string
	ServerIDs                          []string
	Failures                           int
	UpdatedAt                          int64
	Generation                         string
	ApprovedBy                         int64
	// Set only for an explicit configuration edit, never from a read snapshot.
	UpdateChecks *bool
}

// Summary is the polled inventory projection, without configuration or grants.
type Summary struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Revision     string            `json:"revision"`
	State        InstallationState `json:"state"`
	ServerCount  int               `json:"server_count"`
	HasUpdateURL bool              `json:"has_update_url"`
	Failures     int               `json:"failures"`
	UpdatedAt    int64             `json:"updated_at"`
	Error        string            `json:"error,omitempty"`
}

// Settings holds the administrator's manifest-typed configuration.
type Settings map[string]any

// UnmarshalJSON decodes integers without rounding through float64. Leave other
// JSON values (including fractions and overflow) for manifest validation so
// callers can distinguish invalid settings from malformed JSON.
func (s *Settings) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	var values map[string]any
	if err := decoder.Decode(&values); err != nil {
		return err
	}

	for key, value := range values {
		if number, ok := value.(json.Number); ok {
			if n, err := number.Int64(); err == nil {
				values[key] = n
			}
		}
	}

	*s = values

	return nil
}

// View projects the installation for administrators without credential references.
type View struct {
	Revision          string            `json:"revision"`
	Manifest          Manifest          `json:"manifest"`
	Digest            string            `json:"digest"`
	State             InstallationState `json:"state"`
	PreviousManifest  *Manifest         `json:"previous_manifest,omitempty"`
	AuthCallbackURL   string            `json:"auth_callback_url,omitempty"`
	Error             string            `json:"error,omitempty"`
	Settings          Settings          `json:"settings"`
	ConfiguredSecrets []string          `json:"configured_secrets"`
	ServerIDs         []string          `json:"server_ids"`
	Failures          int               `json:"failures"`
	UpdatedAt         int64             `json:"updated_at"`
}

// Config replaces settings and server scope for a reviewed package digest.
type Config struct {
	Digest    string   `json:"digest"`
	Settings  Settings `json:"settings"`
	ServerIDs []string `json:"server_ids"`
	Automatic *bool    `json:"automatic,omitempty"`
}

// Approval binds trust to the exact package, permissions and destinations.
// Server assignments are granted independently by saving Config.
type Approval struct {
	Digest      string   `json:"digest"`
	Permissions []string `json:"permissions"`
	Hosts       []string `json:"hosts"`
}

// Run exposes delivery status without the underlying event or worker lease.
type Run struct {
	Revision     string   `json:"revision"`
	ID           int64    `json:"id"`
	ServerID     string   `json:"server_id"`
	EventID      string   `json:"event_id"`
	Type         string   `json:"type"`
	State        RunState `json:"state"`
	Error        string   `json:"error,omitempty"`
	Attempts     int      `json:"attempts"`
	CanRetry     bool     `json:"can_retry"`
	RetryBlocked string   `json:"retry_blocked,omitempty"`
	CreatedAt    int64    `json:"created_at"`
	UpdatedAt    int64    `json:"updated_at"`

	NoticeOutcome       NoticeOutcome       `json:"notice_outcome,omitempty"`
	ServerAction        model.ServerAction  `json:"server_action,omitempty"`
	ServerActionOutcome ServerActionOutcome `json:"server_action_outcome,omitempty"`
	OperationID         string              `json:"operation_id,omitempty"`
	OperationAvailable  bool                `json:"operation_available,omitempty"`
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

func readInputText(value string, out []byte) (int, bool) {
	if len(value) <= len(out) {
		copy(out, value)
	}

	return len(value), true
}

// Work identifies one leased attempt. The repository rechecks the persisted
// grant and package before exposing settings or authorizing a host operation.
type Work struct {
	Run
	PluginID, Generation, Lease string
	Trigger                     Trigger
}
