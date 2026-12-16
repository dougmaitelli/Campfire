package model

import (
	"maps"
	"slices"
	"time"
)

// SameRuntimeConfiguration ignores display metadata when comparing saved settings.
func SameRuntimeConfiguration(a, b ServerConfiguration) bool {
	return a.RestartPolicy.Effective() == b.RestartPolicy.Effective() && a.SparkID == b.SparkID && a.EmberID == b.EmberID && a.Image == b.Image && a.StartupCommand == b.StartupCommand && a.StartupOverride == b.StartupOverride &&
		a.CPULimit == b.CPULimit && a.MemoryMB == b.MemoryMB && a.DiskMB == b.DiskMB && a.GameIntegration == b.GameIntegration &&
		maps.Equal(a.Variables, b.Variables) && slices.Equal(a.Ports, b.Ports)
}

// Server is a saved game server configuration; runtime state is not persisted.
type Server struct {
	ID                  string               `json:"id"`
	OwnerUserID         int64                `json:"owner_user_id"`
	Permissions         []PermissionID       `json:"permissions"`
	RetainedReservation *ReservationSnapshot `json:"-"`
	CanManageAccess     bool                 `json:"can_manage_access"`
	ServerConfiguration
	SparkName              string                  `json:"spark_name"`
	GameAddressDefault     string                  `json:"game_address_default"`
	GameAddressPort        int                     `json:"game_address_port"`
	ConsoleCommands        bool                    `json:"console_commands"`
	EmberName              string                  `json:"ember_name"`
	EmberArtURL            string                  `json:"ember_art_url,omitempty"`
	EmberHash              string                  `json:"ember_hash"`
	DeploymentRevision     string                  `json:"deployment_revision,omitempty"`
	EmberUpdateAvailable   bool                    `json:"ember_update_available"`
	EmberReviewRequired    bool                    `json:"ember_review_required"`
	DeploymentSyncRequired bool                    `json:"deployment_sync_required"`
	PortDescriptions       map[string]string       `json:"port_descriptions,omitempty"`
	VariableTypes          map[string]VariableType `json:"variable_types,omitempty"`
	SavedataAvailable      bool                    `json:"savedata_available"`
	Status                 RuntimeState            `json:"status"`
	CreatedAt              time.Time               `json:"created_at"`
}

// ServerConfiguration contains operator-authored metadata, placement, and reservations.
type ServerConfiguration struct {
	RestartPolicy RestartPolicy `json:"restart_policy,omitempty"`
	// GameAddress is operator-authored display metadata, never runtime networking.
	GameAddress     string            `json:"game_address"`
	StartupOverride string            `json:"startup_override,omitempty"`
	GameIntegration bool              `json:"game_integration"`
	Name            string            `json:"name"`
	Description     string            `json:"description"`
	SparkID         string            `json:"spark_id"`
	EmberID         string            `json:"ember_id"`
	Image           string            `json:"image"`
	StartupCommand  string            `json:"startup_command,omitempty"`
	Variables       map[string]string `json:"variables"`
	CPULimit        float64           `json:"cpu_limit"`
	MemoryMB        int64             `json:"memory_mb"`
	DiskMB          int64             `json:"disk_mb"`
	Ports           []ServerPort      `json:"ports"`
}

// ServerPort reserves a host port and maps it to a container port.
type ServerPort struct {
	BindIP        string          `json:"bind_ip"`
	HostPort      int             `json:"host_port"`
	ContainerPort int             `json:"container_port"`
	Protocol      NetworkProtocol `json:"protocol"`
}
