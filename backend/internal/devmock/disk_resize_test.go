//go:build !production

package devmock

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

func TestPendingShrinkReinstallAndTransfer(t *testing.T) {
	ctx := t.Context()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "mock.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	r := &Runtime{db: db.ORM(), now: time.Now}
	if err := r.db.AutoMigrate(&runtimeRecord{}, &transferRecord{}, &transferDeployment{}, &backupRecord{}); err != nil {
		t.Fatal(err)
	}

	d := model.Deployment{ServerID: "game", Configuration: model.RuntimeConfiguration{DiskMB: 1}}
	source := newRecord("source", d)
	source.State = model.RuntimeStateStopped
	source.AppliedDiskMB = new(int64(16))

	source.Files = map[string]string{"world": strings.Repeat("x", (1<<20)+1)}
	if err := r.db.Create(&source).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := r.Action(ctx, "source", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionReinstall}); err == nil {
		t.Fatal("oversized non-clean reinstall accepted")
	}

	saved, err := r.load(ctx, "source", "game")
	if err != nil || saved.AppliedDiskMB == nil || *saved.AppliedDiskMB != 16 || saved.Files["world"] != source.Files["world"] {
		t.Fatal("failed reinstall changed source")
	}

	if _, err := r.stageDeployment(ctx, "target", d); err != nil {
		t.Fatal(err)
	}

	archive := func() transferRecord {
		b, err := json.Marshal(transferPayload{Runtime: source})
		if err != nil {
			t.Fatal(err)
		}

		sum := sha256.Sum256(b)

		return transferRecord{ServerID: "game", SparkID: "target", ID: "transfer", Data: b, Size: int64(len(b)), Digest: hex.EncodeToString(sum[:]), State: model.JobStateReceiving}
	}

	entry := archive()
	if _, err := r.transferOperation(ctx, &entry, model.JobRequest{Operation: model.JobOperationImport}); err == nil {
		t.Fatal("oversized import accepted")
	}

	source.Files["world"] = "fits"

	entry = archive()
	for _, op := range []model.JobOperation{model.JobOperationImport, model.JobOperationActivate} {
		if _, err := r.transferOperation(ctx, &entry, model.JobRequest{Operation: op}); err != nil {
			t.Fatal(err)
		}
	}

	s, err := r.Action(ctx, "target", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionStatus})
	if err != nil || s.VerifiedDiskMB == nil || *s.VerifiedDiskMB != 1 || !s.DiskQuotaEnforced {
		t.Fatal("destination did not apply its own quota", s, err)
	}
}

func TestDiskResizeNeedsAnApplyingOperation(t *testing.T) {
	for _, spark := range []string{"mock-europe", "mock-america"} {
		t.Run(spark, func(t *testing.T) {
			ctx := t.Context()

			db, err := database.Open(ctx, filepath.Join(t.TempDir(), "mock.db"))
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})

			now := time.Now()

			r := &Runtime{db: db.ORM(), now: func() time.Time { return now }}
			if err := r.db.AutoMigrate(&runtimeRecord{}, &sparkClientRecord{}); err != nil {
				t.Fatal(err)
			}

			d := model.Deployment{ServerID: "game", Configuration: model.RuntimeConfiguration{DiskMB: 16}}
			rec := newRecord(spark, d)

			rec.State = model.RuntimeStateRunning
			if err := r.db.Create(&rec).Error; err != nil {
				t.Fatal(err)
			}

			deploy := func(mb int64) {
				t.Helper()

				d.Configuration.DiskMB = mb
				if _, err := r.Deploy(ctx, spark, d); err != nil {
					t.Fatal(err)
				}
			}
			action := func(a model.ServerAction) model.RuntimeStatus {
				t.Helper()

				s, err := r.Action(ctx, spark, model.RuntimeRequest{ServerID: d.ServerID, Action: a})
				if err != nil {
					t.Fatal(err)
				}

				return s
			}
			check := func(mb int64) {
				t.Helper()

				s := action(model.ServerActionStatus)
				if s.RunningResources == nil || s.RunningResources.DiskMB == nil || *s.RunningResources.DiskMB != mb {
					t.Fatalf("expected current disk %d: %+v", mb, s.RunningResources)
				}

				if s.VerifiedDiskMB != nil && *s.VerifiedDiskMB != mb {
					t.Fatalf("incorrect verified quota %d", *s.VerifiedDiskMB)
				}
			}

			deploy(32)
			check(16)

			if _, err := r.Files(ctx, spark, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationMkdir, Path: "world2"}); err != nil {
				t.Fatal(err)
			}

			if spark == "mock-europe" {
				check(32)
			} else {
				check(16)
			}

			deploy(8)
			action(model.ServerActionRestart)

			now = now.Add(lifecycleDuration)

			check(8)
			deploy(0)
			check(8)
			action(model.ServerActionRestart)

			now = now.Add(lifecycleDuration)

			check(0)
		})
	}
}
