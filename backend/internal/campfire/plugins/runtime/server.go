package runtime

import (
	"encoding/json"
	"strconv"
	"strings"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"
)

// ServerInfo holds only the approved projections for one invocation. ID also
// binds every projection to the trigger, even when servers.read is absent.
type ServerInfo struct {
	ID, Name, State string
	Metrics         *ServerMetrics
	Settings        *ServerSettings
	GameState       *ServerGameState
	metricsJSON     []byte
	settingsJSON    []byte
	gameJSON        []byte
}

// ServerMetrics excludes Spark diagnostics and host-wide measurements.
type ServerMetrics struct {
	CPUPercent     *float64             `json:"cpu_percent,omitempty"`
	MemoryBytes    *int64               `json:"memory_bytes,omitempty"`
	DiskBytes      *int64               `json:"disk_bytes,omitempty"`
	DiskAccounting model.DiskAccounting `json:"disk_accounting,omitempty"`
}

// ServerSettings is an allowlist, never a serialization of the server config.
type ServerSettings struct {
	CPULimit        float64 `json:"cpu_limit"`
	MemoryMB        int64   `json:"memory_mb"`
	DiskMB          int64   `json:"disk_mb"`
	RestartPolicy   string  `json:"restart_policy"`
	GameIntegration bool    `json:"game_integration"`
}

// ServerGameState keeps custom keys distinct from built-in counts.
type ServerGameState struct {
	Players  *int           `json:"players,omitempty"`
	Capacity *int           `json:"capacity,omitempty"`
	Fields   map[string]any `json:"fields,omitempty"`
}

func (s *sandbox) readServer(field string, out []byte) int32 {
	server := &s.Server
	if server.ID == "" || server.ID != s.Trigger.ServerID() {
		return -2
	}

	switch field {
	case "metrics":
		return readSnapshot(out, s.Manifest.Allows(plugins.PermissionServerMetrics), server.Metrics, &server.metricsJSON)
	case "settings":
		return readSnapshot(out, s.Manifest.Allows(plugins.PermissionServerSettings), server.Settings, &server.settingsJSON)
	case "game_state":
		return readSnapshot(out, s.Manifest.Allows(plugins.PermissionServerGameState), server.GameState, &server.gameJSON)
	}

	if key, ok := strings.CutPrefix(field, "game_state."); ok {
		if !s.Manifest.Allows(plugins.PermissionServerGameState) {
			return -2
		}

		return server.GameState.read(key, out)
	}

	if !s.Manifest.Allows(plugins.PermissionServerRead) {
		return -2
	}

	switch field {
	case "id":
		return readText(out, server.ID)
	case "name":
		return readText(out, server.Name)
	case "state":
		return readText(out, server.State)
	default:
		return -2
	}
}

func (g *ServerGameState) read(field string, out []byte) int32 {
	switch field {
	case "players":
		if g != nil && g.Players != nil {
			return readText(out, strconv.Itoa(*g.Players))
		}
	case "capacity":
		if g != nil && g.Capacity != nil {
			return readText(out, strconv.Itoa(*g.Capacity))
		}
	default:
		key, ok := strings.CutPrefix(field, "fields.")
		if !ok || !model.ValidGameEventType(key) {
			return -2
		}

		if g == nil {
			return -1
		}

		value, found := g.Fields[key]
		if !found {
			return -1
		}

		data, err := json.Marshal(value)
		if err != nil {
			return -2
		}

		return readBytes(out, data)
	}

	return -1
}

// Size probes and subsequent reads share the exact same encoding.
func readSnapshot[T any](out []byte, allowed bool, value *T, encoded *[]byte) int32 {
	if !allowed {
		return -2
	}

	if value == nil {
		return -1
	}

	if *encoded == nil {
		data, err := json.Marshal(value)
		if err != nil {
			return -2
		}

		*encoded = data
	}

	return readBytes(out, *encoded)
}
