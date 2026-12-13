//go:build !production

package devspark

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

func legacyDB(t *testing.T) (*database.Database, string) {
	t.Helper()
	dir := t.TempDir()

	db, err := database.Open(t.Context(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	return db, filepath.Join(dir, "sparks")
}

func TestFreshFixturePermissionsRemainDistinctFromLegacy(t *testing.T) {
	world := newRecord("node", deployment("node", "world"))
	world.Files = fileTree{"config/server.conf": "setting=value"}

	inv := fixtureInventory{stage: t.TempDir(), volumes: map[string]*runtimeRecord{world.ServerID: &world}}
	if err := inv.publish(t.Context(), time.Unix(1700000000, 0)); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]fs.FileMode{".": 0755, "config": 0755, "config/server.conf": 0644} {
		info, err := os.Stat(filepath.Join(inv.stage, "node", "runtime", "world", "data", name))
		if err != nil {
			t.Fatal(err)
		}

		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s: fresh fixture mode %o, want %o", name, got, want)
		}
	}
}

func TestMigrationRejectsUnsafePathWithoutReplacingVolume(t *testing.T) {
	db, root := legacyDB(t)
	ctx := t.Context()
	registerTestSparks(t, db.ORM(), "chosen")

	record := newRecord("chosen", deployment("chosen", "world"))
	record.State = model.RuntimeStateStopped

	record.Files = fileTree{"../../state.json": "outside", "save.dat": "good"}
	if err := db.ORM().AutoMigrate(&record); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Create(&record).Error; err != nil {
		t.Fatal(err)
	}

	if r, err := Open(ctx, db.ORM(), Options{Directory: root}); err == nil {
		r.Close()
		t.Fatal("published an unsafe volume")
	}

	if _, err := os.Stat(filepath.Join(root, "nodes")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("published a partial world: %v", err)
	}
	// Fix only the invalid source row; retry must still own the original data.
	delete(record.Files, "../../state.json")

	if err := db.ORM().Save(&record).Error; err != nil {
		t.Fatal(err)
	}

	r, err := Open(ctx, db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}

	r.Close()
	// Recover the crash boundary: the SQL commit is durable but the final
	// directory rename is not. Reopening must finish publication, not reseed.
	if err := os.Rename(filepath.Join(root, "nodes"), filepath.Join(root, importStage)); err != nil {
		t.Fatal(err)
	}

	r, err = Open(ctx, db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	if got := fileOn(t, r, "chosen", model.FileOperationRead, model.FileRequest{ServerID: "world", Path: "save.dat"}); string(got.Data) != "good" {
		t.Fatalf("lost recovered bytes: %q", got.Data)
	}

	if other, err := Open(ctx, db.ORM(), Options{Directory: t.TempDir()}); err == nil {
		other.Close()
		t.Fatal("silently opened a different node root")
	}
}

func TestMigrationResumesPartialTransferAndCopy(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "source", "target")

	ctx := t.Context()
	if err := db.ORM().AutoMigrate(&runtimeRecord{}, &transferRecord{}, &transferDeployment{}); err != nil {
		t.Fatal(err)
	}

	source := newRecord("source", deployment("source", "world"))
	source.State = model.RuntimeStateStopped
	source.Files = fileTree{"save.dat": "edited world", "world/level.dat": "level", "empty/": ""}
	source.FileModes = map[string]uint32{"save.dat": 0750, "empty": 0711}
	target := deployment("target", "world")

	copyTarget := newRecord("target", deployment("target", "clone"))
	for _, row := range []any{&source, &copyTarget, &transferDeployment{ServerID: target.ServerID, SparkID: "target", Deployment: storedDeployment(target)}} {
		if err := db.ORM().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	// This archive exists only in the frozen export, not the live backup table.
	frozenBackup := backupRecord{ServerID: source.ServerID, Name: "frozen.tar.gz", CreatedAt: time.Unix(1730000000, 0).UTC(), Files: map[string]string{"literal": "\x00archive:AGFyY2hpdmU6WVdKag=="}}
	envelope := transferPayload{ID: "move", Runtime: source, Backups: []backupRecord{frozenBackup}}

	export, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}

	hash := sha256.Sum256(export)
	digest := hex.EncodeToString(hash[:])
	length := int64(len(export))
	backup := []byte("a partially transferred portable backup")

	bh := sha256.Sum256(backup)
	if err := db.ORM().Create(&[]transferRecord{
		{ID: "move", SparkID: "source", ServerID: "world", State: model.JobStateReady, Size: length, Digest: digest, Data: export},
		{ID: "move", SparkID: "target", ServerID: "world", State: model.JobStateReceiving, Size: length, Digest: digest, Data: export[:10]},
		{ID: "copy", SparkID: "target", ServerID: "clone", State: model.JobStateReceiving, Size: int64(len(backup)), Digest: hex.EncodeToString(bh[:]), ArchiveFormat: "backup", ArchiveName: "copy.tar.gz", Data: backup[:5]},
	}).Error; err != nil {
		t.Fatal(err)
	}

	coordinator := database.ServerJob{ID: "move", Type: model.JobTransfer, SourceServerID: "world", TargetServerID: "world", SourceSparkID: "source", TargetSparkID: "target", Status: model.JobRunning, Step: model.JobCopying, Attempt: 1, TotalBytes: length, TransferredBytes: 10, Digest: digest, Data: "{}"}
	if err := db.ORM().Create(&coordinator).Error; err != nil {
		t.Fatal(err)
	}

	r, err := Open(ctx, db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	move := transferTestJob{t: t, runtime: r, id: "move", server: "world"}
	chunk := move.call("source", model.JobRequest{Operation: model.JobOperationRead})

	received := move.call("target", model.JobRequest{Operation: model.JobOperationStatus})
	if !bytes.HasPrefix(chunk.Data, []byte{0x1f, 0x8b}) || received.Offset != 10 || received.Digest != chunk.Digest || received.Size != chunk.Size {
		t.Fatalf("receiver does not match converted export: %+v", received)
	}

	if err := db.ORM().Take(&coordinator, "id = ?", "move").Error; err != nil {
		t.Fatal(err)
	}

	if coordinator.TotalBytes != chunk.Size || coordinator.Digest != chunk.Digest || coordinator.TransferredBytes != received.Offset {
		t.Fatal("coordinator holds the obsolete JSON archive identity")
	}

	move.call("target", model.JobRequest{Operation: model.JobOperationWrite, Offset: received.Offset, Data: chunk.Data[received.Offset:]})

	if got := move.call("target", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateImported {
		t.Fatal(got)
	}

	move.call("target", model.JobRequest{Operation: model.JobOperationActivate})

	if got := fileOn(t, r, "target", model.FileOperationRead, model.FileRequest{ServerID: "world", Path: "save.dat"}); string(got.Data) != "edited world" {
		t.Fatalf("activated wrong volume: %q", got.Data)
	}

	// Both the imported live volume and the resumed frozen export retain
	// the simulator's defaults, including implicitly created parents.
	for _, spark := range []string{"source", "target"} {
		for name, want := range map[string]fs.FileMode{".": 0700, "world": 0700, "world/level.dat": 0600, "save.dat": 0750, "empty": 0711} {
			info, err := os.Stat(filepath.Join(root, "nodes", spark, "runtime", "world", "data", name))
			if err != nil {
				t.Fatal(err)
			}

			if got := info.Mode().Perm(); got != want {
				t.Fatalf("%s/%s: mode %o, want %o", spark, name, got, want)
			}
		}
	}

	action(t, r, "target", model.RuntimeRequest{ServerID: "world", Action: model.ServerActionRestore, OperationID: "restore-frozen", Content: frozenBackup.Name})
	awaitSuccess(t, r, "target", "world")

	if got := fileOn(t, r, "target", model.FileOperationReadChunk, model.FileRequest{ServerID: "world", Path: "literal"}); string(got.Data) != "\x00archive:YWJj" {
		t.Fatalf("frozen backup marker not decoded exactly once: %x", got.Data)
	}

	copyJob := transferTestJob{t: t, runtime: r, id: "copy", server: "clone"}
	if got := copyJob.call("target", model.JobRequest{Operation: model.JobOperationStatus}); got.Offset != 5 || got.Digest != hex.EncodeToString(bh[:]) {
		t.Fatalf("copy checkpoint: %+v", got)
	}

	copyJob.reject("target", model.JobRequest{Operation: model.JobOperationWrite, Data: []byte("WRONG")})

	if ack := copyJob.call("target", model.JobRequest{Operation: model.JobOperationWrite, Offset: 5, Data: backup[5:]}); ack.Offset != int64(len(backup)) {
		t.Fatalf("didn't resume copy: %+v", ack)
	}
}

func insertLegacyRows(t *testing.T, db *database.Database, rows ...any) {
	t.Helper()

	if err := db.ORM().AutoMigrate(&runtimeRecord{}, &backupRecord{}, &transferRecord{}, &transferDeployment{}); err != nil {
		t.Fatal(err)
	}

	for _, row := range rows {
		if err := db.ORM().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationResumesCopyDiscardedBeforePrepare(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "target")

	target := newRecord("target", deployment("target", "clone"))
	job := database.ServerJob{ID: "copy", Type: model.JobCopy, SourceServerID: "original", SourceSparkID: "source", TargetServerID: target.ServerID, TargetSparkID: target.SparkID, Status: model.JobCancelling, Step: model.JobCopying}
	receipt := transferRecord{ID: job.ID, SparkID: target.SparkID, ServerID: target.ServerID, State: model.JobStateDiscarded}
	insertLegacyRows(t, db, &target, &job, &receipt)

	r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	copyJob := transferTestJob{t: t, runtime: r, id: job.ID, server: target.ServerID}
	if got := copyJob.call("target", model.JobRequest{Operation: model.JobOperationDiscard, ArchiveFormat: "backup"}); got.State != model.JobStateDiscarded {
		t.Fatalf("discard replay: %+v", got)
	}
	// Cancellation must be allowed to clean up the target's copy archive.
	// It need not exist if prepare never ran.
	_, err = r.Files(t.Context(), "target", model.FileRequest{ServerID: target.ServerID, Operation: model.FileOperationBackupDelete, Path: "copy.tar.gz"})

	var missing *model.FileError
	if err != nil && (!errors.As(err, &missing) || missing.Code != model.FileNotFound) {
		t.Fatalf("copy cleanup fenced after replay: %v", err)
	}
}

func TestMigrationRejectsAmbiguousCopyReceipts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*database.ServerJob, *transferRecord)
	}{
		{"not cancelling", func(j *database.ServerJob, _ *transferRecord) { j.Status = model.JobRunning }},
		{"different target", func(j *database.ServerJob, _ *transferRecord) { j.TargetSparkID = "other" }},
		{"not discarded", func(_ *database.ServerJob, p *transferRecord) { p.State = model.JobStateReceiving }},
		{"prepared archive", func(_ *database.ServerJob, p *transferRecord) { p.Size, p.ArchiveName = 9, "copy.tar.gz" }},
		{"unknown format", func(_ *database.ServerJob, p *transferRecord) { p.ArchiveFormat = "unknown" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := database.ServerJob{ID: "copy", Type: model.JobCopy, TargetServerID: "clone", TargetSparkID: "target", Status: model.JobCancelling}
			p := transferRecord{ID: j.ID, SparkID: j.TargetSparkID, ServerID: j.TargetServerID, State: model.JobStateDiscarded}
			tc.change(&j, &p)

			if err := importJob(t.Context(), nil, t.TempDir(), []transferRecord{p}, j, time.Time{}, nil, nil); err == nil {
				t.Fatal("accepted ambiguous copy checkpoint")
			}
		})
	}
}

func TestMigrationPublishedCopyUsesVerifiedReceipt(t *testing.T) {
	at := time.Date(2025, 4, 12, 10, 0, 0, 0, time.UTC)
	ember := model.Ember{Schema: 1, ID: "test-game", Name: "Game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", WorkDir: "/home/container", User: "1000:1000"}
	options := model.BackupOptions{Mode: model.BackupModeFull, Definition: &model.BackupDefinition{Ember: ember, Configuration: model.ServerConfiguration{Name: "Source", EmberID: ember.ID, Image: "alpine:latest", CPULimit: 1, MemoryMB: 512}}}

	const encoded = "\x00archive:/wAB"

	original := backupRecord{Name: "full-copy.tar.gz", Files: map[string]string{"world.dat": encoded, "invalid.txt": "\x00archive:bad!"}, Options: options, CreatedAt: at}

	data, err := backupArchive(original)
	if err != nil {
		t.Fatal(err)
	}

	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])

	for _, tc := range []string{"later upload timestamp", "damaged receipt", "truncated receipt"} {
		t.Run(tc, func(t *testing.T) {
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "target")

			target := newRecord("target", deployment("target", "clone"))
			published := original
			published.ServerID = target.ServerID
			receipt := transferRecord{ID: "copy", SparkID: "target", ServerID: "clone", State: model.JobStatePublished, Size: int64(len(data)), Digest: digest, ArchiveFormat: "backup", ArchiveName: original.Name, Data: data}

			switch tc {
			case "later upload timestamp":
				published.CreatedAt = at.Add(time.Minute)
			case "damaged receipt":
				receipt.Data = bytes.Clone(data)
				receipt.Data[len(data)-1] ^= 1
			case "truncated receipt":
				receipt.Data = data[:len(data)-1]
			}

			job := database.ServerJob{ID: receipt.ID, Type: model.JobCopy, SourceServerID: "source", SourceSparkID: "source", TargetServerID: target.ServerID, TargetSparkID: target.SparkID, Status: model.JobRunning, Step: model.JobImporting, Digest: digest, TotalBytes: receipt.Size}
			insertLegacyRows(t, db, &target, &receipt, &published, &job)

			r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
			if tc != "later upload timestamp" {
				// The backup map in these cases reproduces the advertised digest.
				// It must not conceal a damaged or incomplete transport receipt.
				if err == nil {
					r.Close()
					t.Fatal("accepted corrupt published copy")
				}

				if !strings.Contains(err.Error(), "published copy archive identity mismatch") {
					t.Fatal(err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			defer r.Close()

			copyJob := transferTestJob{t: t, runtime: r, id: "copy", server: "clone"}
			if result := copyJob.call("target", model.JobRequest{Operation: model.JobOperationImport}); result.State != model.JobStatePublished || result.Digest != digest {
				t.Fatalf("lost acknowledged publication: %+v", result)
			}

			got := fileOn(t, r, "target", model.FileOperationBackupRead, model.FileRequest{ServerID: "clone", Path: original.Name})
			if got.Size != int64(len(data)) || !bytes.Equal(got.Data, data) {
				t.Fatal("published backup does not match the sender's bytes")
			}

			restore := func(id string) []byte {
				t.Helper()
				action(t, r, "target", model.RuntimeRequest{ServerID: "clone", Action: model.ServerActionRestore, OperationID: id, Content: original.Name})
				awaitSuccess(t, r, "target", "clone")

				return fileOn(t, r, "target", model.FileOperationReadChunk, model.FileRequest{ServerID: "clone", Path: "world.dat"}).Data
			}
			if got := restore("restore-copy"); !bytes.Equal(got, []byte{255, 0, 1}) {
				t.Fatalf("restored copy = %x", got)
			}

			if got := fileOn(t, r, "target", model.FileOperationReadChunk, model.FileRequest{ServerID: "clone", Path: "invalid.txt"}); string(got.Data) != original.Files["invalid.txt"] {
				t.Fatalf("invalid marker changed: %x", got.Data)
			}

			copyJob.call("target", model.JobRequest{Operation: model.JobOperationActivate})

			q := model.FileRequest{ServerID: "clone", Path: original.Name, Size: int64(len(data))}
			fileOn(t, r, "target", model.FileOperationBackupDelete, q)
			// A modern upload with identical members, placement, name and size
			// but a different gzip timestamp does not have legacy provenance.
			replacement := bytes.Clone(data)
			replacement[4] ^= 1
			q.UploadID = fileOn(t, r, "target", model.FileOperationBackupUploadBegin, q).UploadID
			q.Data = replacement
			fileOn(t, r, "target", model.FileOperationBackupUploadChunk, q)
			q.Data = nil
			fileOn(t, r, "target", model.FileOperationBackupUploadCommit, q)

			if got := restore("restore-upload"); string(got) != encoded {
				t.Fatalf("literal member of modern replacement was decoded: %x", got)
			}
		})
	}
}

func TestMigrationRetiredSourceAcknowledgesCleanupReplay(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "source", "target")

	target := newRecord("target", deployment("target", "world"))
	target.State, target.Files = model.RuntimeStateStopped, fileTree{"save": "after cutover"}
	// Activation moved the only legacy volume row and deleted the staged
	// configuration. The panel committed placement but not the final job step.
	ember := model.Ember{Schema: 1, ID: "test-game", Name: "Game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", WorkDir: "/home/container", User: "1000:1000"}
	stamp := time.Unix(1700000000, 0).UTC().Format(time.RFC3339)
	panel := database.Server{ID: "world", Name: "World", SparkID: "target", EmberID: ember.ID, Image: "alpine:latest", CPULimit: 1, MemoryMB: 512, CreatedAt: stamp, Variables: map[string]string{}, Ports: []model.ServerPort{}}
	job := database.ServerJob{ID: "move", Type: model.JobTransfer, SourceServerID: "world", TargetServerID: "world", SourceSparkID: "source", TargetSparkID: "target", Status: model.JobRunning, Step: model.JobCleanup}
	insertLegacyRows(t, db, &database.Ember{ID: ember.ID, Name: ember.Name, Definition: ember, CreatedAt: stamp}, &panel, &target, &job, &[]transferRecord{
		{ID: job.ID, SparkID: "source", ServerID: "world", State: model.JobStateRetired},
		{ID: job.ID, SparkID: "target", ServerID: "world", State: model.JobStateActive},
	})

	r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	move := transferTestJob{t: t, runtime: r, id: job.ID, server: "world"}
	if got := move.call("target", model.JobRequest{Operation: model.JobOperationActivate}); got.State != model.JobStateActive {
		t.Fatal(got)
	}

	if got := move.call("source", model.JobRequest{Operation: model.JobOperationCleanup}); got.State != model.JobStateRetired {
		t.Fatal(got)
	}

	if got := fileOn(t, r, "target", model.FileOperationRead, model.FileRequest{ServerID: "world", Path: "save"}); string(got.Data) != "after cutover" {
		t.Fatal("replayed cleanup disturbed the active placement")
	}
}

func TestMigrationResumesFrozenTransferWithUnreadableEntries(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "source", "target", "next")
	t.Cleanup(func() {
		if err := devfixture.RemoveWorldDirectory(root); err != nil {
			t.Error(err)
		}
	})

	source := newRecord("source", deployment("source", "world"))
	source.State = model.RuntimeStateStopped
	source.Files = fileTree{"locked/": "", "locked/save": "\xff\x00world"}
	source.FileModes = map[string]uint32{".": 0710, "locked": 0, "locked/save": 0}
	target := deployment("target", "world")

	payload, err := json.Marshal(transferPayload{Runtime: source})
	if err != nil {
		t.Fatal(err)
	}

	hash := sha256.Sum256(payload)
	digest := hex.EncodeToString(hash[:])

	const offset = 10
	insertLegacyRows(t, db, &source, &transferDeployment{ServerID: target.ServerID, SparkID: "target", Deployment: storedDeployment(target)}, &[]transferRecord{
		{ID: "move", SparkID: "source", ServerID: "world", State: model.JobStateReady, Size: int64(len(payload)), Digest: digest, Data: payload},
		{ID: "move", SparkID: "target", ServerID: "world", State: model.JobStateReceiving, Size: int64(len(payload)), Digest: digest, Data: payload[:offset]},
	})

	r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	move := transferTestJob{t: t, runtime: r, id: "move", server: "world"}
	export := move.call("source", model.JobRequest{Operation: model.JobOperationRead})

	got := move.call("target", model.JobRequest{Operation: model.JobOperationStatus})
	if got.Offset != offset || got.Digest != export.Digest || int64(len(export.Data)) != export.Size {
		t.Fatalf("partial receipt does not match export: %+v", got)
	}

	move.call("target", model.JobRequest{Operation: model.JobOperationWrite, Data: export.Data[:offset]})

	if got := move.call("target", model.JobRequest{Operation: model.JobOperationWrite, Offset: offset, Data: export.Data[offset:]}); got.Offset != export.Size {
		t.Fatalf("could not resume converted receipt: %+v", got)
	}

	if imported := move.call("target", model.JobRequest{Operation: model.JobOperationImport}); imported.State != model.JobStateImported {
		t.Fatalf("could not import locked data: %+v", imported)
	}

	if activated := move.call("target", model.JobRequest{Operation: model.JobOperationActivate}); activated.State != model.JobStateActive {
		t.Fatal(activated)
	}

	if retired := move.call("source", model.JobRequest{Operation: model.JobOperationCleanup}); retired.State != model.JobStateRetired {
		t.Fatalf("could not retire locked source: %+v", retired)
	}

	// Inspect each mode before granting the test process enough access to
	// inspect its children. Both archive headers must survive publication.
	data := filepath.Join(root, "nodes", "target", "runtime", "world", "data")

	info, err := os.Stat(data)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0710 {
		t.Fatalf("published root mode %o, want 0710", info.Mode().Perm())
	}

	locked := filepath.Join(data, "locked")
	for _, name := range []string{locked, filepath.Join(locked, "save")} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}

		if info.Mode().Perm() != 0 {
			t.Fatalf("%s: published mode %o, want 000", name, info.Mode().Perm())
		}

		if err := os.Chmod(name, 0700); err != nil {
			t.Fatal(err)
		}
	}

	if got := fileOn(t, r, "target", model.FileOperationReadChunk, model.FileRequest{ServerID: "world", Path: "locked/save"}); string(got.Data) != source.Files["locked/save"] {
		t.Fatalf("frozen save data: %x", got.Data)
	}

	deploy(t, r, deployment("next", "world"))
	next := transferTestJob{t: t, runtime: r, id: "next-move", server: "world"}
	next.upload("target", "next")

	if got := next.call("next", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateImported {
		t.Fatalf("second move did not import: %+v", got)
	}

	info, err = os.Stat(filepath.Join(root, "nodes", "next", "runtime", "world", "data"))
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0710 {
		t.Fatalf("ordinary move published root mode %o, want 0710", info.Mode().Perm())
	}
}
