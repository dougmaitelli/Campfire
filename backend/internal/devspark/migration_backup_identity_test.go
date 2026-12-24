//go:build !production

package devspark

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
)

func TestMigrationReconcilesLibraryCreationSize(t *testing.T) {
	db, root := legacyDB(t)
	ctx := t.Context()
	registerTestSparks(t, db.ORM(), "node")

	world := newRecord("node", deployment("node", "world"))
	ember := model.Ember{Schema: 1, ID: "game", Name: "Game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", WorkDir: "/home/container", User: "1000:1000", SavedataPaths: []model.SavedataPath{{Path: ".campfire-upload-old"}, {Path: "world"}}}
	options := model.BackupOptions{Mode: model.BackupModeFull, Definition: &model.BackupDefinition{Ember: ember, Configuration: model.ServerConfiguration{Name: "Retained world", EmberID: ember.ID, Image: "alpine:latest", CPULimit: 1, MemoryMB: 512}}}
	b := backupRecord{ServerID: world.ServerID, Name: "full-edited.tar.gz", Files: map[string]string{"world/save": "unique save"}, Options: options, CreatedAt: time.Unix(1700000000, 0).UTC()}

	metadata, err := json.Marshal(backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: options})
	if err != nil {
		t.Fatal(err)
	}

	members := maps.Clone(b.Files)
	members[model.BackupMetadataName] = string(metadata)

	data, err := devfixture.Archive(members, b.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}

	b.Size = int64(len(alternateCopyEncoding(t, data)))
	catalog := database.Backup{ID: "library", Name: b.Name, Size: b.Size, Local: true, LocalStore: "spark:node", LocalKey: world.ServerID + "/" + b.Name, Portable: true, Pinned: true, Mode: options.Mode}
	insertLegacyRows(t, db, &world, &b, &catalog)

	r, err := Open(ctx, db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	backups := service.NewBackupService(repository.NewBackupRepository(db.ORM()), &service.ServerLifecycleService{DeploymentService: service.DeploymentService{Sparks: service.NewSparkService(repository.NewSparkRepository(db.ORM()), nil), Remote: r}}, nil)

	row, err := backups.Store.ByID(ctx, catalog.ID)
	if err != nil {
		t.Fatal(err)
	}

	want := catalog

	want.Size = int64(len(data))
	if row != want {
		t.Fatalf("reconciled catalog: %+v, want %+v", row, want)
	}

	read := func(ctx context.Context, offset int64) (model.FileResult, error) {
		return backups.ReadArchive(ctx, row.ID, offset)
	}

	got, err := read(ctx, 0)
	if err != nil || !bytes.Equal(got.Data, data) {
		t.Fatalf("library download changed original full-snapshot metadata: %v", err)
	}

	imports := service.NewBackupImports(t.TempDir(), model.DefaultUploadLimit)

	token, err := imports.Prepare(ctx, 1, row, read)
	if err != nil {
		t.Fatal(err)
	}
	defer imports.Cancel(1, token)

	if err := imports.With(1, token, func(u *service.BackupUpload) error {
		if u.Manifest.Definition.Configuration.Name != "Retained world" || !slices.Equal(u.Manifest.Definition.Ember.SavedataPaths, []model.SavedataPath{{Path: "world"}}) {
			return errors.New("library creation lost the original configuration or retained obsolete save declarations")
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationPreservesImmutableCatalogIdentity(t *testing.T) {
	for _, name := range []string{"mismatched digest", "unverifiable remote", "immutable size", "matching blob"} {
		t.Run(name, func(t *testing.T) {
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "node")

			world := newRecord("node", deployment("node", "world"))
			b := backupRecord{ServerID: world.ServerID, Name: "old.tar.gz", Files: map[string]string{"file": "archive"}, CreatedAt: time.Unix(1700000000, 0).UTC()}

			current, err := devfixture.Archive(b.Files, b.CreatedAt)
			if err != nil {
				t.Fatal(err)
			}

			old := alternateCopyEncoding(t, current)
			sum := sha256.Sum256(old)
			catalog := database.Backup{ID: "old", ServerID: world.ServerID, Name: b.Name, Local: true, Size: int64(len(old)), Digest: hex.EncodeToString(sum[:]), Mode: model.BackupModeFull}

			switch name {
			case "unverifiable remote":
				catalog.Digest, catalog.Remote, catalog.Size = "", true, int64(len(current)) // equal length is not proof
			case "immutable size":
				b.Archive = old
				catalog.Remote, catalog.Size = true, catalog.Size+1
			case "matching blob":
				b.Archive, catalog.Remote = old, true
			}

			insertLegacyRows(t, db, &world, &b, &catalog)

			r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
			if name == "matching blob" {
				if err != nil {
					t.Fatal(err)
				}

				defer r.Close()

				if got := fileOn(t, r, "node", model.FileOperationBackupRead, model.FileRequest{ServerID: world.ServerID, Path: b.Name}); !bytes.Equal(got.Data, old) {
					t.Fatal("re-encoded matching immutable copy")
				}
			} else {
				if err == nil {
					r.Close()
					t.Fatal("accepted an unverifiable catalog identity")
				}

				if !strings.Contains(err.Error(), world.ServerID+"/"+b.Name) || !strings.Contains(err.Error(), "catalog") {
					t.Fatal(err)
				}

				var persisted backupRecord
				if err := db.ORM().Take(&persisted, "server_id = ? AND name = ?", b.ServerID, b.Name).Error; err != nil || !maps.Equal(persisted.Files, b.Files) || !bytes.Equal(b.Archive, persisted.Archive) {
					t.Fatalf("lost the rejected backup: %v", err)
				}

				if _, err := os.Stat(filepath.Join(root, "nodes")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("published failed migration: %v", err)
				}
			}

			var stored database.Backup
			if err := db.ORM().Take(&stored, "id = ?", catalog.ID).Error; err != nil || stored != catalog {
				t.Fatalf("changed immutable catalog: %+v: %v", stored, err)
			}
		})
	}
}

func TestMigrationReconcilesBothPublishedCopyPlacements(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "matching receipt"
		if conflict {
			name = "conflicting source digest"
		}

		t.Run(name, func(t *testing.T) {
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "sender", "receiver")

			source := newRecord("sender", deployment("sender", "original"))
			target := newRecord("receiver", deployment("receiver", "clone"))
			b := backupRecord{ServerID: source.ServerID, Name: model.CopyArchiveName("copy"), Files: map[string]string{"save": "user progress"}, CreatedAt: time.Unix(1700000000, 0).UTC()}

			sourceBytes, err := devfixture.Archive(b.Files, b.CreatedAt)
			if err != nil {
				t.Fatal(err)
			}

			wire := alternateCopyEncoding(t, sourceBytes)
			sum := sha256.Sum256(wire)
			p := transferRecord{ID: "copy", SparkID: target.SparkID, ServerID: target.ServerID, State: model.JobStatePublished, ArchiveFormat: "backup", ArchiveName: b.Name, Data: wire, Size: int64(len(wire)), Digest: hex.EncodeToString(sum[:])}
			job := database.ServerJob{ID: p.ID, Type: model.JobCopy, SourceServerID: source.ServerID, SourceSparkID: source.SparkID, TargetServerID: target.ServerID, TargetSparkID: target.SparkID, Status: model.JobRunning, Step: model.JobImporting, Digest: p.Digest, TotalBytes: p.Size}
			copyRow := b
			copyRow.ServerID, copyRow.CreatedAt = target.ServerID, b.CreatedAt.Add(time.Minute)
			destCatalog := database.Backup{ID: "receiver-catalog", ServerID: target.ServerID, Name: b.Name, Local: true, Size: int64(len(sourceBytes))}
			srcCatalog := database.Backup{ID: "sender-catalog", ServerID: source.ServerID, Name: b.Name, Local: true, Size: p.Size, Digest: p.Digest, Remote: true}

			if conflict {
				bad := sha256.Sum256(sourceBytes)
				srcCatalog.Digest = hex.EncodeToString(bad[:])
			}

			insertLegacyRows(t, db, &source, &target, &b, &copyRow, &p, &job, &srcCatalog, &destCatalog)

			r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
			if conflict {
				if err == nil {
					r.Close()
					t.Fatal("discarded source catalog identity")
				}

				if !strings.Contains(err.Error(), srcCatalog.ID) {
					t.Fatal(err)
				}

				var saved transferRecord
				if err := db.ORM().Take(&saved, "id = ?", p.ID).Error; err != nil || !bytes.Equal(wire, saved.Data) {
					t.Fatalf("lost authoritative receipt: %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}

				defer r.Close()

				for _, world := range []*runtimeRecord{&source, &target} {
					got := fileOn(t, r, world.SparkID, model.FileOperationBackupRead, model.FileRequest{ServerID: world.ServerID, Path: b.Name})
					if !bytes.Equal(got.Data, wire) {
						t.Fatalf("%s did not preserve published bytes", world.ServerID)
					}
				}

				destCatalog.Size = p.Size
			}

			var stored database.Backup
			if err := db.ORM().Take(&stored, "id = ?", destCatalog.ID).Error; err != nil || stored.Size != destCatalog.Size {
				t.Fatalf("destination catalog: %+v: %v", stored, err)
			}
		})
	}
}

func TestMigrationBackupSelection(t *testing.T) {
	for _, tc := range []struct {
		name, optional, member string
		missing, valid         bool
	}{
		{"obsolete optional", ".campfire-upload-old", "", true, true},
		{"unrecorded absence", "optional", "", false, false},
		{"format one requires explicit root", "optional", "optional/save", false, false},
		{"missing root has contents", "optional", "optional/save", true, false},
		{"unselected content", "optional", "other", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "node")

			world := newRecord("node", deployment("node", "world"))

			world.State, world.Files = model.RuntimeStateStopped, fileTree{"save": "changed"}

			b := backupRecord{ServerID: world.ServerID, Name: "savedata-old.tar.gz", Files: map[string]string{"save": "required"}, Options: model.BackupOptions{Mode: model.BackupModeSavedata, Paths: []model.SavedataPath{{Path: "save", Required: true}, {Path: tc.optional}}}}
			if tc.member != "" {
				b.Files[tc.member] = "kept"
			}

			if tc.missing {
				b.Missing = []string{tc.optional}
			}

			insertLegacyRows(t, db, &world, &b)

			r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}

				defer r.Close()

				action(t, r, "node", model.RuntimeRequest{ServerID: world.ServerID, Action: model.ServerActionRestore, OperationID: "restore-save", Content: b.Name})
				awaitSuccess(t, r, "node", world.ServerID)

				if got := fileOn(t, r, "node", model.FileOperationRead, model.FileRequest{ServerID: world.ServerID, Path: "save"}); string(got.Data) != "required" {
					t.Fatalf("did not restore the captured save: %q", got.Data)
				}

				return
			}

			if err == nil {
				r.Close()
				t.Fatal("retired original rows for an unrestorable backup")
			}

			if !strings.Contains(err.Error(), b.ServerID+"/"+b.Name) || !strings.Contains(err.Error(), tc.optional) && (tc.member == "" || !strings.Contains(err.Error(), tc.member)) {
				t.Fatal(err)
			}

			var stored backupRecord
			if err := db.ORM().Take(&stored, "server_id = ? AND name = ?", b.ServerID, b.Name).Error; err != nil || !maps.Equal(stored.Files, b.Files) || !slices.Equal(stored.Missing, b.Missing) || !slices.Equal(stored.Options.Paths, b.Options.Paths) {
				t.Fatalf("rejected capture lost original rows: %v", err)
			}
		})
	}
}
