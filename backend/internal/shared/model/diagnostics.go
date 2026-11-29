package model

// SparkLogLine contains only an allowlisted Spark message, never structured attributes.
type SparkLogLine struct {
	At      int64  `json:"at"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// SparkDiagnostics is an on-demand host snapshot, not container utilization.
// Nil measurements indicate an unavailable source, not a zero reading.
type SparkDiagnostics struct {
	LogicalCPUs        *int     `json:"logical_cpus,omitempty"`
	ClockMS            int64    `json:"clock_ms"`
	Load1              *float64 `json:"load_1"`
	MemoryTotalBytes   *uint64  `json:"memory_total_bytes"`
	MemoryFreeBytes    *uint64  `json:"memory_free_bytes"`
	DiskTotalBytes     *uint64  `json:"disk_total_bytes,omitempty"`
	DiskUsedBytes      *uint64  `json:"disk_used_bytes,omitempty"`
	DiskAvailableBytes *uint64  `json:"disk_available_bytes"`
}
