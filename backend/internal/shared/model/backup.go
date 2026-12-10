package model

import (
	"strings"
	"time"

	"campfire/internal/shared/utils"
	"campfire/internal/shared/workprogress"
)

// RetentionPreset selects calendar buckets instead of count/age limits for a location.
type RetentionPreset string

// Supported server retention policies, selected independently for each location.
const (
	RetentionCustom  RetentionPreset = ""
	RetentionDaily3  RetentionPreset = "daily_3"
	RetentionDaily7  RetentionPreset = "daily_7"
	RetentionWeekly  RetentionPreset = "weekly"
	RetentionMonthly RetentionPreset = "monthly"
)

// Valid reports whether this preset is supported.
func (p RetentionPreset) Valid() bool {
	_, ok := p.CalendarLimits()
	return p == RetentionCustom || ok
}

// CalendarLimits returns the number of occupied days, weeks and months to retain.
func (p RetentionPreset) CalendarLimits() ([3]int, bool) {
	switch p {
	case RetentionDaily3:
		return [3]int{3, 0, 0}, true
	case RetentionDaily7:
		return [3]int{7, 0, 0}, true
	case RetentionWeekly:
		return [3]int{7, 4, 0}, true
	case RetentionMonthly:
		return [3]int{7, 4, 3}, true
	default:
		return [3]int{}, false
	}
}

// BackupPolicy selects storage and opt-in retention for one server.
type BackupPolicy struct {
	LocalPreset      RetentionPreset `json:"local_preset,omitempty"`
	RemotePreset     RetentionPreset `json:"remote_preset,omitempty"`
	Savedata         BackupRetention `json:"savedata"`
	Storage          BackupStorage   `json:"storage"`
	LocalKeepLast    int             `json:"local_keep_last"`
	LocalMaxAgeDays  int             `json:"local_max_age_days"`
	RemoteKeepLast   int             `json:"remote_keep_last"`
	RemoteMaxAgeDays int             `json:"remote_max_age_days"`
}

// BackupRetention limits local and remote copies of one backup mode.
type BackupRetention struct {
	LocalPreset      RetentionPreset `json:"local_preset,omitempty"`
	RemotePreset     RetentionPreset `json:"remote_preset,omitempty"`
	LocalKeepLast    int             `json:"local_keep_last"`
	LocalMaxAgeDays  int             `json:"local_max_age_days"`
	RemoteKeepLast   int             `json:"remote_keep_last"`
	RemoteMaxAgeDays int             `json:"remote_max_age_days"`
}

// Retention preserves the original policy fields as the full-backup limits.
func (p BackupPolicy) Retention(mode BackupMode) BackupRetention {
	if mode.Normalized() == BackupModeSavedata {
		return p.Savedata
	}

	return BackupRetention{LocalPreset: p.LocalPreset, RemotePreset: p.RemotePreset, LocalKeepLast: p.LocalKeepLast, LocalMaxAgeDays: p.LocalMaxAgeDays, RemoteKeepLast: p.RemoteKeepLast, RemoteMaxAgeDays: p.RemoteMaxAgeDays}
}

// BackupSource grants one bounded download for an off-host restore. It is never
// stored in server configuration, status, audit details or execution history.
type BackupSource struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

// Backup describes a cataloged archive and its available copies.
type Backup struct {
	WorkProgress *workprogress.Snapshot `json:"work_progress,omitempty"`
	ID           string                 `json:"id"`
	DisplayName  string                 `json:"display_name"`
	Pinned       bool                   `json:"pinned"`
	Portable     bool                   `json:"portable"`
	Mode         BackupMode             `json:"mode"`
	Name         string                 `json:"name"`
	Size         int64                  `json:"size"`
	ModifiedAt   time.Time              `json:"modified_at"`
	Local        bool                   `json:"local"`
	Remote       bool                   `json:"remote"`
	State        BackupState            `json:"state"`
	Error        string                 `json:"error,omitempty"`
}

// BackupChanges edits catalog metadata without changing archive identities.
type BackupChanges struct {
	DisplayName *string `json:"display_name,omitempty"`
	Pinned      *bool   `json:"pinned,omitempty"`
}

// CatalogBackup identifies an archive and its owning server in the backup catalog.
type CatalogBackup struct {
	Backup
	ServerID   string `json:"server_id,omitempty"`
	ServerName string `json:"server_name"`
	// Current storage location, not historical origin or server association.
	LocalSparkID    string `json:"local_spark_id,omitempty"`
	LocalSparkName  string `json:"local_spark_name,omitempty"`
	CanDownload     bool   `json:"can_download"`
	CanEdit         bool   `json:"can_edit"`
	CanDelete       bool   `json:"can_delete"`
	CanCreateServer bool   `json:"can_create_server"`
}

// BackupName restricts archives to immutable operation identifiers.
func BackupName(name string) bool {
	if !strings.HasSuffix(name, ".tar.gz") {
		return false
	}

	id := strings.TrimSuffix(name, ".tar.gz")
	if utils.IsValidResourceID(id) {
		return true
	}

	for _, mode := range []BackupMode{BackupModeFull, BackupModeSavedata} {
		if suffix, ok := strings.CutPrefix(id, string(mode)+"-"); ok && utils.IsValidResourceID(suffix) {
			return true
		}
	}

	return false
}
