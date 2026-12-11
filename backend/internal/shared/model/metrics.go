package model

// ResourceUsage contains measured usage; nil values mean unavailable, never zero.
// CPU percent uses one logical CPU as 100%. DiskAccounting explains disk units.
type ResourceUsage struct {
	ServerID          string         `json:"server_id"`
	State             RuntimeState   `json:"state"`
	StartedAt         int64          `json:"started_at,omitempty"`
	StoppedAt         int64          `json:"stopped_at,omitempty"`
	CPUPercent        *float64       `json:"cpu_percent"`
	MemoryBytes       *int64         `json:"memory_bytes"`
	DiskBytes         *int64         `json:"disk_bytes"`
	DiskAccounting    DiskAccounting `json:"disk_accounting,omitempty"`
	SampledAt         int64          `json:"sampled_at"`
	DiskSampledAt     int64          `json:"disk_sampled_at"`
	SampleAgeSeconds  int64          `json:"sample_age_seconds"`
	DiskAgeSeconds    int64          `json:"disk_age_seconds"`
	ContainerError    string         `json:"container_error"`
	DiskError         string         `json:"disk_error"`
	DiskQuotaEnforced bool           `json:"disk_quota_enforced"`
	DiskQuotaError    string         `json:"disk_quota_error"`
}

// ResourceUsageSummary exposes measurements and diagnostic presence without raw error text.
type ResourceUsageSummary struct {
	ServerID          string         `json:"server_id"`
	State             RuntimeState   `json:"state"`
	StartedAt         int64          `json:"started_at,omitempty"`
	StoppedAt         int64          `json:"stopped_at,omitempty"`
	CPUPercent        *float64       `json:"cpu_percent"`
	MemoryBytes       *int64         `json:"memory_bytes"`
	DiskBytes         *int64         `json:"disk_bytes"`
	DiskAccounting    DiskAccounting `json:"disk_accounting,omitempty"`
	SampledAt         int64          `json:"sampled_at"`
	DiskSampledAt     int64          `json:"disk_sampled_at"`
	SampleAgeSeconds  int64          `json:"sample_age_seconds"`
	DiskAgeSeconds    int64          `json:"disk_age_seconds"`
	DiskQuotaEnforced bool           `json:"disk_quota_enforced"`
	HasContainerError bool           `json:"has_container_error"`
	HasDiskError      bool           `json:"has_disk_error"`
	HasDiskQuotaError bool           `json:"has_disk_quota_error"`
}

// Summary preserves unknown (nil) measurements independently of reported errors.
func (u ResourceUsage) Summary() ResourceUsageSummary {
	return ResourceUsageSummary{
		ServerID: u.ServerID, State: u.State, StartedAt: u.StartedAt, StoppedAt: u.StoppedAt,
		CPUPercent: u.CPUPercent, MemoryBytes: u.MemoryBytes, DiskBytes: u.DiskBytes, DiskAccounting: u.DiskAccounting,
		SampledAt: u.SampledAt, DiskSampledAt: u.DiskSampledAt, SampleAgeSeconds: u.SampleAgeSeconds, DiskAgeSeconds: u.DiskAgeSeconds,
		DiskQuotaEnforced: u.DiskQuotaEnforced, HasContainerError: u.ContainerError != "", HasDiskError: u.DiskError != "", HasDiskQuotaError: u.DiskQuotaError != "",
	}
}
