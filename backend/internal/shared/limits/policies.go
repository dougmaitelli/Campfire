// Package limits defines application policies shared by validation and execution.
package limits

import "time"

// Day is a fixed elapsed duration, not a calendar day in a local time zone.
const Day = 24 * time.Hour

// DaySeconds is the same fixed duration for Unix timestamp arithmetic.
const DaySeconds = int64(Day / time.Second)

// History defaults and bounds are expressed in days.
const (
	DefaultAuditRetentionDays        = 90
	DefaultOperationRetentionDays    = 90
	DefaultNotificationRetentionDays = 30
	MaxResourceRetentionDays         = 365
)

// Shared limits keep validation, runtime policies, and CLI defaults consistent.
const (
	ResourceNameLength       = 100
	DescriptionLength        = 1000
	GameAddressLength        = 2048
	ServerMinCPU             = 0.1
	MaxCPU                   = 1024
	MinMemoryMiB             = 64
	MaxMemoryMiB             = 1 << 20
	MaxDiskMiB               = 1 << 30
	MaxSparkPortRanges       = 128
	MaxServerPorts           = 32
	MaxEmberPortDeclarations = 128
	MinPort                  = 1
	MaxPort                  = 65535
	UsernameMin              = 3
	UsernameMax              = 64
	PasswordMin              = 15
	PasswordMax              = 1024
	MFADevicesMax            = 10
	PasswordRequireUppercase = true
	PasswordRequireLowercase = true
	PasswordRequireNumber    = true
	PasswordRequireSymbol    = true
	DisplayNameMax           = 100
	EmailMax                 = 254
	PasswordIterations       = 600000
	PasswordKeyBytes         = 32
	PasswordAlgorithm        = "pbkdf2-sha256"

	SessionLifetime              = 12 * time.Hour
	SessionIdleTimeout           = 30 * time.Minute
	PersistentSessionLifetime    = 30 * Day
	PersistentSessionIdleTimeout = 7 * Day
	RecentAuthenticationWindow   = 15 * time.Minute
	SessionTouchInterval         = time.Minute
	MaxSessionsPerUser           = 20

	LoginWindow               = time.Minute
	LoginGlobalAttempts       = 100
	LoginClientAttempts       = 10
	LoginClients              = 4096
	BackupRetentionCopies     = 1000
	BackupRetentionDays       = 36500
	LogCaptureBytes           = 64 << 10
	ConsoleFrameBytes         = 8 << 10
	ConsoleErrorBytes         = 256
	ConsoleStreamIDLength     = 128
	ConsoleStreamsPerSpark    = 16
	DocumentNodes             = 100000
	GameMediaNameLength       = 128
	GameMediaIDLength         = 64
	GamePlayers               = 1000000
	GameFields                = 32
	GameFieldNameLength       = 64
	GameFieldLabelLength      = 128
	GameFieldStringLength     = 1024
	GameFieldListItems        = 64
	MinimumFreshSeconds       = 15
	FreshIntervals            = 3
	DefaultGameEventRetention = 30 * Day
	DefaultGameEventLimit     = 10000
	MinGameEventRetentionDays = 1
	MaxGameEventRetentionDays = 3650
	MaxGameEventLimit         = 100000
	DefaultAlertPercent       = 90
	DefaultAlertDuration      = 2 * time.Minute
	MaxAlertDuration          = Day
	DefaultAlertHealth        = true
)

// ArchiveResultRetention keeps completed archive outcomes available for response
// recovery. It is independent of the time allowed for a human conflict decision.
const ArchiveResultRetention = 15 * time.Minute

// SampleFreshSeconds returns the shared lifetime of a collected container sample.
func SampleFreshSeconds(interval int64) int64 {
	return max(MinimumFreshSeconds, FreshIntervals*interval)
}

// DiskFreshSeconds allows slower disk scans at least two minutes between readings.
func DiskFreshSeconds(interval int64) int64 {
	return max(120, FreshIntervals*interval)
}
