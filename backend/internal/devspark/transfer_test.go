//go:build !production

package devspark

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"campfire/internal/shared/model"
	"time"
)

type transferTestJob struct {
	t       *testing.T
	runtime *Runtime
	id      string
	server  string
}

func (j transferTestJob) call(spark string, q model.JobRequest) model.JobResult {
	j.t.Helper()
	q.ID, q.ServerID = j.id, j.server

	result, err := j.runtime.Job(j.t.Context(), spark, q)
	if err != nil {
		j.t.Fatalf("%s %s: %v", spark, q.Operation, err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for result.State == model.JobStateImporting || result.State == model.JobStateExporting {
		if time.Now().After(deadline) {
			j.t.Fatalf("stalled %s: %+v", q.Operation, result)
		}

		time.Sleep(time.Millisecond)

		result, err = j.runtime.Job(j.t.Context(), spark, model.JobRequest{ID: j.id, ServerID: j.server, Operation: model.JobOperationStatus})
		if err != nil {
			j.t.Fatal(err)
		}
	}

	return result
}

func (j transferTestJob) reject(spark string, q model.JobRequest) {
	j.t.Helper()

	q.ID, q.ServerID = j.id, j.server
	if got, err := j.runtime.Job(j.t.Context(), spark, q); err == nil {
		j.t.Fatalf("%s unexpectedly accepted %s: %+v", spark, q.Operation, got)
	}
}

func (j transferTestJob) upload(source, target string) model.JobResult {
	j.t.Helper()
	archive := j.call(source, model.JobRequest{Operation: model.JobOperationExport})
	j.call(target, model.JobRequest{Operation: model.JobOperationPrepare, Size: archive.Size, Digest: archive.Digest})

	for offset := int64(0); offset < archive.Size; {
		chunk := j.call(source, model.JobRequest{Operation: model.JobOperationRead, Offset: offset})

		ack := j.call(target, model.JobRequest{Operation: model.JobOperationWrite, Offset: offset, Data: chunk.Data})
		if ack.Offset != offset+int64(len(chunk.Data)) || len(chunk.Data) == 0 {
			j.t.Fatalf("lost transfer bytes at %d: acknowledged %d", offset, ack.Offset)
		}

		offset = ack.Offset
	}

	return archive
}

func TestTransferSourceRetainedUntilDestinationActivation(t *testing.T) {
	ctx := t.Context()
	r := newTestRuntime(t, "source", "target")
	d := deployment("source", "game")
	install(t, r, d)

	const world = "\xff\x00world"

	q := model.FileRequest{ServerID: d.ServerID, Path: "world.dat", Revision: "absent", Size: int64(len(world)), Operation: model.FileOperationUploadBegin}

	begin, err := r.Files(ctx, "source", q)
	if err != nil {
		t.Fatal(err)
	}

	q.UploadID, q.Operation, q.Data = begin.UploadID, model.FileOperationUploadChunk, []byte(world)
	if _, err := r.Files(ctx, "source", q); err != nil {
		t.Fatal(err)
	}

	q.Operation, q.Data = model.FileOperationUploadCommit, nil
	if _, err := r.Files(ctx, "source", q); err != nil {
		t.Fatal(err)
	}

	action(t, r, "source", model.RuntimeRequest{Action: model.ServerActionBackup, ServerID: d.ServerID, OperationID: "before", BackupOptions: model.BackupOptions{Mode: model.BackupModeFull}})
	awaitSuccess(t, r, "source", d.ServerID)

	backupName := model.BackupModeFull.ArchiveName("before")

	deploy(t, r, deployment("target", d.ServerID))
	// An incomplete upload belongs to the source process, not the snapshot.
	pending := model.FileRequest{ServerID: d.ServerID, Path: "in-flight", Revision: "absent", Size: 8}
	pending.UploadID = fileOn(t, r, "source", model.FileOperationUploadBegin, pending).UploadID
	pending.Data = []byte("partial")
	fileOn(t, r, "source", model.FileOperationUploadChunk, pending)

	job := transferTestJob{t: t, runtime: r, id: "move", server: d.ServerID}
	archive := job.upload("source", "target")
	cleanup := model.JobRequest{Operation: model.JobOperationCleanup}

	if got := job.call("target", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateImported {
		t.Fatalf("did not import: %+v", got)
	}

	read := func(spark string, op model.FileOperation, path string) []byte {
		t.Helper()
		return fileOn(t, job.runtime, spark, op, model.FileRequest{ServerID: d.ServerID, Path: path}).Data
	}
	if got := read("source", model.FileOperationReadChunk, "world.dat"); string(got) != world {
		t.Fatalf("source files changed before activation: %q", got)
	}

	backupBytes := read("source", model.FileOperationBackupRead, backupName)
	if len(backupBytes) == 0 {
		t.Fatal("missing source backup")
	}
	// Lose the receiver's process state after import, but before cutover.
	reopened := reopenRuntime(t, r)
	job.runtime = reopened
	activate := model.JobRequest{Operation: model.JobOperationActivate}
	job.call("target", activate)

	if snapshot := job.call("source", model.JobRequest{Operation: model.JobOperationRead}); snapshot.Size != archive.Size || snapshot.Digest != archive.Digest || len(snapshot.Data) == 0 {
		t.Fatal("source archive removed before cleanup")
	}

	if _, err := reopened.Files(ctx, "target", model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationWrite, Path: "new.txt", Revision: "absent", Data: []byte("after cutover")}); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if retired := job.call("source", cleanup); retired.State != model.JobStateRetired {
			t.Fatal("source not retired", retired)
		}

		job.call("target", activate)
	}

	job.reject("source", model.JobRequest{Operation: model.JobOperationRead})
	job.reject("target", model.JobRequest{Operation: model.JobOperationDiscard})

	if _, err := reopened.Files(ctx, "source", model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationReadChunk, Path: "world.dat"}); err == nil {
		t.Fatal("retired source still serves game files")
	}

	if got := read("target", model.FileOperationReadChunk, "new.txt"); string(got) != "after cutover" {
		t.Fatal("replayed activation replaced the live destination")
	}

	if got := read("target", model.FileOperationReadChunk, "world.dat"); string(got) != world {
		t.Fatalf("destination world changed: %q", got)
	}

	if got := read("target", model.FileOperationBackupRead, backupName); !bytes.Equal(got, backupBytes) {
		t.Fatal("destination backup differs after cleanup")
	}
}

func TestTransferReleaseAndRetirementWithOpenUploads(t *testing.T) {
	r := newTestRuntime(t, "spark", "target")
	install(t, r, deployment("spark", "game"))
	deploy(t, r, deployment("target", "game"))

	game := stageGameFile(t, r, "game", "pending", "a", 2)
	backup := model.FileRequest{ServerID: "game", Path: model.BackupModeFull.ArchiveName("pending"), Size: 2}
	backup.UploadID = uploadFileOp(t, r, model.FileOperationBackupUploadBegin, backup).UploadID
	backup.Data = []byte("a")
	uploadFileOp(t, r, model.FileOperationBackupUploadChunk, backup)

	job := transferTestJob{t: t, runtime: r, id: "aborted", server: "game"}
	job.call("spark", model.JobRequest{Operation: model.JobOperationExport})
	job.call("spark", model.JobRequest{Operation: model.JobOperationRelease})

	game.Offset, game.Data = 1, []byte("b")
	backup.Offset, backup.Data = 1, []byte("b")

	uploadFileOp(t, r, model.FileOperationUploadChunk, game)
	uploadFileOp(t, r, model.FileOperationBackupUploadChunk, backup)

	job.id = "move"
	job.upload("spark", "target")
	job.call("target", model.JobRequest{Operation: model.JobOperationImport})
	job.call("target", model.JobRequest{Operation: model.JobOperationActivate})

	if result := job.call("spark", model.JobRequest{Operation: model.JobOperationCleanup}); result.State != model.JobStateRetired {
		t.Fatalf("source was not retired: %+v", result)
	}

	// The source agent never restarted: the retired server's handles must
	// no longer keep either kind of upload alive or block a node update.
	if err := r.ReinstallSpark(t.Context(), "spark", fixtureSparkVersion); err != nil {
		t.Fatalf("retired uploads blocked the source node update: %v", err)
	}
}

func TestCopyReceiverFencesConflictingReplayAndArchiveIdentity(t *testing.T) {
	r := newTestRuntime(t, "node")
	d := deployment("node", "copy")
	deploy(t, r, d)

	job := transferTestJob{t: t, runtime: r, id: "incoming", server: d.ServerID}
	data := []byte{0xff, 0, 1, 2, 0, 0xfe}
	digest := sha256.Sum256(data)
	prepare := model.JobRequest{Operation: model.JobOperationPrepare, Size: int64(len(data)), Digest: hex.EncodeToString(digest[:]), ArchiveFormat: "backup", ArchiveName: "copy.tar.gz"}
	job.call("node", prepare)

	chunk := model.JobRequest{Operation: model.JobOperationWrite, Data: data[:4]}
	job.call("node", chunk)
	job.reject("node", model.JobRequest{Operation: model.JobOperationWrite, Offset: 1, Data: []byte("BAD")})
	job.reject("node", model.JobRequest{Operation: model.JobOperationWrite, Offset: 3, Data: data[3:5]})
	job.reject("node", model.JobRequest{Operation: model.JobOperationWrite, Offset: 5, Data: data[5:]})

	if replayed := job.call("node", chunk); replayed.Offset != 4 {
		t.Fatal("exact replay changed durable offset", replayed)
	}

	renamed := prepare
	renamed.ArchiveName = "other.tar.gz"
	job.reject("node", renamed)
	job.call("node", model.JobRequest{Operation: model.JobOperationWrite, Offset: 4, Data: []byte{0, 0}})

	if got := job.call("node", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateCorrupt {
		t.Fatalf("corruption not reported: %+v", got)
	}

	job.reject("node", renamed)

	if fresh := job.call("node", prepare); fresh.State != model.JobStateReceiving || fresh.Offset != 0 {
		t.Fatalf("retry did not reset the corrupt bytes: %+v", fresh)
	}

	job.call("node", model.JobRequest{Operation: model.JobOperationWrite, Data: data})

	if got := job.call("node", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateFailed || got.Error == "" {
		t.Fatal("invalid backup with matching transport checksum was published", got)
	}

	job.call("node", model.JobRequest{Operation: model.JobOperationDiscard})
	job.reject("node", chunk)
	job.reject("node", model.JobRequest{Operation: model.JobOperationActivate})
}

func TestCopyPublishesVerifiedArchiveAndRestoresIndependentVolume(t *testing.T) {
	r := newTestRuntime(t, "spark", "target")
	install(t, r, deployment("spark", "game"))
	q := stageGameFile(t, r, "game", "world.dat", "\xff\x00copy", 6)
	uploadFileOp(t, r, model.FileOperationUploadCommit, q)

	ember := model.Ember{Schema: 1, ID: "test-game", Name: "Game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", WorkDir: "/home/container", User: "1000:1000"}
	def := &model.BackupDefinition{Ember: ember, Configuration: model.ServerConfiguration{Name: "Source", EmberID: ember.ID, Image: "alpine:latest", MemoryMB: 512, CPULimit: 1}}
	action(t, r, "spark", model.RuntimeRequest{ServerID: "game", OperationID: "copy", Action: model.ServerActionBackup, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: def}})
	awaitSuccess(t, r, "spark", "game")

	name := model.BackupModeFull.ArchiveName("copy")
	archive := uploadFileOp(t, r, model.FileOperationBackupRead, model.FileRequest{ServerID: "game", Path: name}).Data
	deploy(t, r, deployment("target", "cloned"))
	job := transferTestJob{t: t, runtime: r, id: "copy", server: "cloned"}
	digest := sha256.Sum256(archive)
	job.call("target", model.JobRequest{Operation: model.JobOperationPrepare, ArchiveFormat: "backup", ArchiveName: name, Size: int64(len(archive)), Digest: hex.EncodeToString(digest[:])})
	job.call("target", model.JobRequest{Operation: model.JobOperationWrite, Data: archive})

	if state := job.call("target", model.JobRequest{Operation: model.JobOperationImport}); state.State != model.JobStatePublished {
		t.Fatalf("copy import: %+v", state)
	}

	job.reject("target", model.JobRequest{Operation: model.JobOperationActivate})
	action(t, r, "target", model.RuntimeRequest{ServerID: "cloned", OperationID: "restore", Action: model.ServerActionRestore, Content: name})
	awaitSuccess(t, r, "target", "cloned")
	job.call("target", model.JobRequest{Operation: model.JobOperationActivate})
	uploadFileOp(t, r, model.FileOperationDelete, model.FileRequest{ServerID: "game", Path: "world.dat"})

	if got := fileOn(t, r, "target", model.FileOperationReadChunk, model.FileRequest{ServerID: "cloned", Path: "world.dat"}); string(got.Data) != "\xff\x00copy" {
		t.Fatalf("cloned bytes: %x", got.Data)
	}
}
