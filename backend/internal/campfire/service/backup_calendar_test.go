package service

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

func TestInitialBackupScheduleIsIdempotent(t *testing.T) {
	s, _, _, actor := activityFixture(t)
	input := database.Schedule{InitialBackup: true, ServerID: "game", Name: "Nightly", Action: model.ServerActionBackup, CronExpression: "0 2 * * *"}

	schedule, err := s.Save(t.Context(), actor, input, true)
	if err != nil {
		t.Fatal(err)
	}

	again, err := s.Save(t.Context(), actor, input, true)
	if err != nil || again.ID != schedule.ID || again.Revision != 1 {
		t.Fatal(again, err)
	}

	renamed := input
	renamed.Name = "Different draft"

	if _, err := s.Save(t.Context(), actor, renamed, true); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatalf("different draft name: %v", err)
	}

	limited := actor
	limited.APITokenID = 99
	limited.TokenScopes = accessperm.Expand([]model.PermissionID{accessperm.ServerSchedulesManage, accessperm.ServerBackupsCreate})

	if _, err := s.Save(t.Context(), limited, input, true); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatalf("different token scopes: %v", err)
	}

	// An intervening save owns the next revision even if the fields still match.
	edit := input
	edit.InitialBackup = false
	edit.ID, edit.Revision = schedule.ID, schedule.Revision

	updated, err := s.Save(t.Context(), actor, edit, false)
	if err != nil || updated.Revision <= schedule.Revision {
		t.Fatal(updated, err)
	}

	if _, err := s.Save(t.Context(), actor, input, true); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatalf("replay after intervening save: %v", err)
	}
}

func TestCalendarRetentionUsesIndependentLocationAndModePolicies(t *testing.T) {
	now := time.Date(2026, 1, 12, 2, 0, 0, 0, time.UTC)

	rows := make([]database.Backup, 0, 33)
	for i := range 30 {
		rows = append(rows, database.Backup{Name: fmt.Sprintf("full-%d", i), Local: true, Remote: i > 0, CreatedAt: now.AddDate(0, 0, -i).UnixNano()})
	}

	rows = append(rows, database.Backup{Name: "old-pin", Pinned: true, Local: true, Remote: true}, database.Backup{Name: "save-latest", Mode: model.BackupModeSavedata, Local: true, Remote: true}, database.Backup{Name: "save-older", Mode: model.BackupModeSavedata, Local: true, Remote: true})
	p := model.BackupPolicy{Storage: model.BackupStorageS3, LocalKeepLast: 3, RemotePreset: model.RetentionWeekly, RemoteKeepLast: 1, RemoteMaxAgeDays: 1, Savedata: model.BackupRetention{LocalPreset: model.RetentionMonthly, RemoteKeepLast: 1}}

	local := retainedCopies(rows, p, false, func(r database.Backup) bool { return r.Local }, now)
	if !local["full-2"] || local["full-3"] || !local["old-pin"] || !local["save-latest"] || local["save-older"] {
		t.Fatal(local)
	}

	remote := remoteCandidates(rows, p, now)
	if !remote["full-0"] || !remote["full-6"] || remote["full-7"] || !remote["full-8"] || !remote["full-15"] || remote["full-28"] || !remote["old-pin"] || remote["save-older"] {
		t.Fatal(remote)
	}
	// While the newest upload is pending, do not prune a remote copy based on a local-only replacement.
	onS3 := retainedCopies(rows, p, true, func(r database.Backup) bool { return r.Remote }, now)
	if !onS3["full-7"] {
		t.Fatal(onS3)
	}
}

func TestRetentionClaimRejectsSelectionMadeBeforePolicySave(t *testing.T) {
	f, s, _, _ := backupFixture(t)
	ctx := t.Context()
	id := f.server.ID
	restrictive := model.BackupPolicy{Storage: model.BackupStorageLocal, LocalKeepLast: 1}

	seedBackup(t, f, "older", time.Now().Add(-time.Hour))
	seedBackup(t, f, "newer", time.Now())

	if err := s.discover(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := s.SavePolicy(ctx, id, restrictive); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Store.List(ctx, id)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}

	keep := retainedCopies(rows, restrictive, false, func(b database.Backup) bool { return b.Local }, time.Now())

	old := rows[1]
	if keep[old.Name] {
		t.Fatal("expected old copy selected for deletion")
	}
	// Interleave a committed policy save between selection and the worker's claim.
	if err := s.SavePolicy(ctx, id, model.BackupPolicy{Storage: model.BackupStorageLocal}); err != nil {
		t.Fatal(err)
	}

	claimed, err := s.claimNextRetentionDeletion(ctx, id, time.Now(), true)
	if err != nil || claimed != nil {
		t.Fatal("stale claim", claimed, err)
	}

	row, err := s.Store.Get(ctx, id, old.Name)
	if err != nil || row.LocalDeleting || !row.Local {
		t.Fatal(row, err)
	}
}

func TestRetentionClaimRechecksPinOnDifferentArchive(t *testing.T) {
	f, s, _, _ := backupFixture(t)
	ctx := t.Context()
	id := f.server.ID

	now := time.Now().UTC()
	for i := range 4 {
		seedBackup(t, f, fmt.Sprintf("day-%d", i), now.AddDate(0, 0, -i))
	}

	if err := s.discover(ctx, id); err != nil {
		t.Fatal(err)
	}

	p := model.BackupPolicy{Storage: model.BackupStorageLocal, LocalPreset: model.RetentionDaily3}
	if err := s.SavePolicy(ctx, id, p); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Store.List(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	old := nextRetentionDeletion(rows, p, now, true)
	if old == nil || old.Name != "day-3.tar.gz" {
		t.Fatal("expected oldest ordinary copy to expire", old)
	}

	if _, err := s.Update(ctx, id, "day-0.tar.gz", model.BackupChanges{Pinned: new(true)}); err != nil {
		t.Fatal(err)
	}

	claimed, err := s.claimNextRetentionDeletion(ctx, id, now, true)
	if err != nil || claimed != nil {
		t.Fatal("pin should free a slot for the oldest ordinary copy", claimed, err)
	}

	row, err := s.Store.Get(ctx, id, old.Name)
	if err != nil || row.LocalDeleting || !row.Local {
		t.Fatal(row, err)
	}
}

func TestDisablingS3PausesNewAndPendingRemoteExpiry(t *testing.T) {
	f, s, remote, _ := backupFixture(t)
	ctx := t.Context()
	id := f.server.ID

	now := time.Now()
	for i, name := range []string{"old", "pending", "recent"} {
		seedBackup(t, f, name, now.Add(time.Duration(i)*time.Hour))
	}

	p := model.BackupPolicy{Storage: model.BackupStorageS3}
	if err := s.SavePolicy(ctx, id, p); err != nil {
		t.Fatal(err)
	}

	if err := s.reconcile(ctx, id); err != nil {
		t.Fatal(err)
	}

	pending, err := s.Store.Get(ctx, id, "pending.tar.gz")
	if err != nil {
		t.Fatal(err)
	}

	ok, err := s.Store.BeginDeletion(ctx, id, pending.Name, repository.BackupDeletion{ArchiveID: pending.ID, Remote: true})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}

	p.Storage = model.BackupStorageLocal
	p.RemoteKeepLast = 1

	p.LocalKeepLast = 1
	if err := s.SavePolicy(ctx, id, p); err != nil {
		t.Fatal(err)
	}

	if err := s.reconcile(ctx, id); err != nil {
		t.Fatal(err)
	}

	old, err := s.Store.Get(ctx, id, "old.tar.gz")
	if err != nil || old.Local || !old.Remote || len(remote.objects) != 3 {
		t.Fatal("local expiry should run without touching S3", old, err)
	}

	if err := s.Delete(ctx, id, "recent.tar.gz", model.BackupStorageS3); err != nil {
		t.Fatal(err)
	}

	if len(remote.objects) != 2 {
		t.Fatal("explicit delete blocked")
	}

	p.Storage = model.BackupStorageS3
	if err := s.SavePolicy(ctx, id, p); err != nil {
		t.Fatal(err)
	}

	if err := s.reconcile(ctx, id); err != nil {
		t.Fatal(err)
	}

	if len(remote.objects) != 1 {
		t.Fatal("expected S3 retention to resume", len(remote.objects))
	}
}

func TestRetentionPresetsRoundTripAndValidate(t *testing.T) {
	f, s, _, _ := backupFixture(t)

	p := model.BackupPolicy{Storage: model.BackupStorageLocal, LocalPreset: model.RetentionDaily3, RemotePreset: model.RetentionMonthly, Savedata: model.BackupRetention{LocalPreset: model.RetentionDaily7, RemotePreset: model.RetentionWeekly}}
	if err := s.SavePolicy(t.Context(), f.server.ID, p); err != nil {
		t.Fatal(err)
	}

	actual, err := s.Store.Policy(t.Context(), f.server.ID)
	if err != nil || actual != p {
		t.Fatal(actual, err)
	}

	p.Savedata.RemotePreset = "unsupported"
	if err := s.SavePolicy(t.Context(), f.server.ID, p); err == nil {
		t.Fatal("accepted unknown S3 preset")
	}
}
