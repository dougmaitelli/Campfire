package service

import (
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

// retainedCopies selects recovery points for one location. Rows must be newest first.
// Full and save-data snapshots have separate policies. Pins do not consume slots.
func retainedCopies(rows []database.Backup, policy model.BackupPolicy, remote bool, available func(database.Backup) bool, now time.Time) map[string]bool {
	type period struct{ year, ordinal int }

	type window struct {
		count   int
		buckets [3]map[period]bool
	}

	windows := make(map[model.BackupMode]*window)
	keep := make(map[string]bool)

	for _, row := range rows {
		if !available(row) {
			continue
		}

		if row.Pinned {
			keep[row.Name] = true
			continue
		}

		mode := row.Mode.Normalized()

		w := windows[mode]
		if w == nil {
			w = &window{}
			for i := range w.buckets {
				w.buckets[i] = make(map[period]bool)
			}

			windows[mode] = w
		}

		r := policy.Retention(mode)

		preset, count, age := r.LocalPreset, r.LocalKeepLast, r.LocalMaxAgeDays
		if remote {
			preset, count, age = r.RemotePreset, r.RemoteKeepLast, r.RemoteMaxAgeDays
		}

		if preset == model.RetentionCustom {
			if (count == 0 || w.count < count) && !expiredBackup(row, age, now) {
				keep[row.Name] = true
			}

			w.count++

			continue
		}

		limits, valid := preset.CalendarLimits()
		if !valid {
			keep[row.Name] = true
			continue
		} // Fail closed on unknown persisted policies.

		t := time.Unix(0, row.CreatedAt).UTC()
		y, week := t.ISOWeek()
		periods := [3]period{{t.Year(), t.YearDay()}, {y, week}, {t.Year(), int(t.Month())}}

		for i, p := range periods {
			if !w.buckets[i][p] && len(w.buckets[i]) < limits[i] {
				w.buckets[i][p] = true
				keep[row.Name] = true
			}
		}
	}

	return keep
}
