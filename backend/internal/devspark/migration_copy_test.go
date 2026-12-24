//go:build !production

package devspark

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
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
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archive"
)

// Use the SQLite JSON and compression conventions of the old host, not the
// modern fileTree serializer or the new fixture ZIP writer.
func historicalStarter(t *testing.T) map[string]string {
	t.Helper()

	files := devfixture.Files()

	var buf bytes.Buffer

	z, err := archive.NewWriter(t.Context(), &buf, sampleArchiveName)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasPrefix(name, "world/") && !strings.HasPrefix(name, "config/") {
			continue
		}

		e := archive.Entry{Name: name, Mode: 0600, Size: int64(len(files[name]))}
		if strings.HasSuffix(name, "/") {
			e.Mode = fs.ModeDir | 0700
		}

		if err := z.WriteHeader(e); err != nil {
			t.Fatal(err)
		}

		if !e.Mode.IsDir() {
			if _, err := z.Write([]byte(files[name])); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := z.Close(); err != nil {
		t.Fatal(err)
	}

	files[sampleArchiveName] = encodedFilePrefix + base64.StdEncoding.EncodeToString(buf.Bytes())

	return files
}

// Stand in for a historical DEFLATE implementation: these are valid, different
// compressed bytes for the exact same tar stream, regardless of Go version.
func alternateCopyEncoding(t *testing.T, current []byte) []byte {
	t.Helper()

	r, err := gzip.NewReader(bytes.NewReader(current))
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer

	w, err := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}

	_, err = io.Copy(w, r)
	if err := errors.Join(err, w.Close(), r.Close()); err != nil {
		t.Fatal(err)
	}

	if buf.Len() == len(current) {
		t.Fatal("expected different compressed lengths")
	}

	return buf.Bytes()
}

func TestMigrationResumesHistoricalCopy(t *testing.T) {
	for _, name := range []string{"before prepare", "edited", "partial", "same encoding partial", "complete before publish", "published", "conflicting blob", "later rejection"} {
		t.Run(name, func(t *testing.T) {
			db, root := legacyDB(t)
			ctx := t.Context()
			registerTestSparks(t, db.ORM(), "source", "target")

			source := newRecord("source", deployment("source", "original"))
			source.State = model.RuntimeStateStopped
			source.Files = fileTree{"save": "source world"}
			target := newRecord("target", deployment("target", "clone"))
			other := newRecord("target", deployment("target", "unrelated"))
			stamp := time.Unix(1700000000, 0).UTC()
			ember := model.Ember{Schema: 1, ID: "test-game", Name: "Game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", WorkDir: "/home/container", User: "1000:1000"}
			panel := func(id, spark string) *database.Server {
				return &database.Server{ID: id, Name: id, SparkID: spark, EmberID: ember.ID, Image: "alpine:latest", CPULimit: 1, MemoryMB: 512, CreatedAt: stamp.Format(time.RFC3339), Variables: map[string]string{}, Ports: []model.ServerPort{}}
			}
			b := backupRecord{ServerID: source.ServerID, Name: model.CopyArchiveName("copy"), Options: model.BackupOptions{Mode: model.BackupModeFull, Definition: &model.BackupDefinition{Ember: ember, Configuration: model.ServerConfiguration{Name: "Source", EmberID: ember.ID, Image: "alpine:latest", CPULimit: 1, MemoryMB: 512}}}, Files: source.Files, CreatedAt: stamp}

			data, err := backupArchive(b)
			if err != nil {
				t.Fatal(err)
			}

			old := alternateCopyEncoding(t, data)
			if name == "same encoding partial" {
				old = data
			}

			hash := sha256.Sum256(old)
			job := database.ServerJob{ID: "copy", Type: model.JobCopy, SourceServerID: source.ServerID, SourceSparkID: "source", TargetServerID: target.ServerID, TargetSparkID: "target", Status: model.JobRunning, Step: model.JobCopying, Digest: hex.EncodeToString(hash[:]), TotalBytes: int64(len(old))}
			receiver := transferRecord{ID: job.ID, ServerID: target.ServerID, SparkID: "target", State: model.JobStateReceiving, Size: job.TotalBytes, Digest: job.Digest, ArchiveFormat: "backup", ArchiveName: b.Name, Data: old[:len(old)/2]}

			var checkpoints []any

			switch name {
			case "conflicting blob":
				b.Archive = data // an immutable source must match the coordinator
				fallthrough
			case "partial", "same encoding partial", "later rejection":
				job.TransferredBytes = int64(len(receiver.Data)) - 1 // final ack wasn't checkpointed

				checkpoints = append(checkpoints, &receiver)
				if name == "later rejection" {
					checkpoints = append(checkpoints, &backupRecord{ServerID: source.ServerID, Name: "unrelated.tar.gz", Files: map[string]string{".campfire-upload-lost": "save"}})
				}
			case "complete before publish":
				receiver.Data = old
				job.TransferredBytes = job.TotalBytes - 1
				checkpoints = append(checkpoints, &receiver, &database.Backup{ServerID: b.ServerID, Name: b.Name, Local: true, Remote: true, Size: job.TotalBytes, Digest: job.Digest})
			case "published":
				receiver.State, receiver.Data = model.JobStatePublished, old
				published := b
				published.ServerID, published.CreatedAt = target.ServerID, stamp.Add(time.Minute)
				checkpoints = append(checkpoints, &receiver, &published)
			}

			insertLegacyRows(t, db, append(checkpoints, &database.Ember{ID: ember.ID, Name: ember.Name, Definition: ember, CreatedAt: stamp.Format(time.RFC3339)}, panel(source.ServerID, "source"), panel(target.ServerID, "target"), &source, &target, &other, &b, &job)...)
			files := historicalStarter(t)

			for _, id := range []string{other.ServerID, target.ServerID} {
				if name == "edited" && id == target.ServerID {
					files["eula.txt"] = "custom rules"
				}

				raw, err := json.Marshal(files)
				if err != nil {
					t.Fatal(err)
				}

				if err := db.ORM().Exec("UPDATE runtime_records SET files = ? WHERE server_id = ?", string(raw), id).Error; err != nil {
					t.Fatal(err)
				}
			}

			r, err := Open(ctx, db.ORM(), Options{Directory: root})
			if name == "conflicting blob" || name == "later rejection" {
				if err == nil {
					r.Close()
					t.Fatal("accepted irreconcilable archive")
				}

				want := "stored copy archive does not match coordinator"
				if name == "later rejection" {
					want = ".campfire-upload-lost"
				}

				if !strings.Contains(err.Error(), want) {
					t.Fatal(err)
				}

				var persisted database.ServerJob
				if err := db.ORM().Take(&persisted, "id = ?", job.ID).Error; err != nil {
					t.Fatal(err)
				}

				if persisted.TotalBytes != job.TotalBytes || persisted.Digest != job.Digest || persisted.TransferredBytes != job.TransferredBytes {
					t.Fatal("changed coordinator on failed migration")
				}

				var saved transferRecord
				if err := db.ORM().Take(&saved, "id = ?", job.ID).Error; err != nil {
					t.Fatal(err)
				}

				if saved.Digest != job.Digest || !bytes.Equal(saved.Data, receiver.Data) {
					t.Fatal("changed receiver on failed migration")
				}

				if _, err := os.Stat(filepath.Join(root, "nodes")); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("published a failed migration: %v", err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			defer r.Close()

			read := func(id, path string) string {
				return string(fileOn(t, r, "target", model.FileOperationReadChunk, model.FileRequest{ServerID: id, Path: path}).Data)
			}
			if got := read(other.ServerID, "eula.txt"); got != devfixture.Files()["eula.txt"] {
				t.Fatalf("unrelated starter changed: %q", got)
			}

			if err := db.ORM().Take(&job, "id = ?", job.ID).Error; err != nil {
				t.Fatal(err)
			}

			want := data

			var received int64

			switch name {
			case "same encoding partial":
				received = int64(len(receiver.Data))
			case "complete before publish":
				want, received = old, int64(len(receiver.Data))
			case "published":
				want = old

				got := fileOn(t, r, "target", model.FileOperationBackupRead, model.FileRequest{ServerID: target.ServerID, Path: b.Name})
				if !bytes.Equal(got.Data, old) {
					t.Fatal("published bytes were replaced by a reconstruction")
				}
			}

			sum := sha256.Sum256(want)
			if job.Digest != hex.EncodeToString(sum[:]) || job.TotalBytes != int64(len(want)) || job.TransferredBytes != received {
				t.Fatalf("inconsistent coordinator checkpoint: %+v", job)
			}

			if name == "partial" || name == "same encoding partial" || name == "complete before publish" {
				result := (transferTestJob{t: t, runtime: r, id: job.ID, server: target.ServerID}).call("target", model.JobRequest{Operation: model.JobOperationStatus})
				if result.State != model.JobStateReceiving || result.Offset != received || result.Digest != job.Digest || result.Size != job.TotalBytes {
					t.Fatalf("inconsistent receiver: %+v", result)
				}
			}

			handler := service.NewCopyService(repository.NewCopyRepository(db.ORM()), &service.ServerLifecycleService{DeploymentService: service.DeploymentService{Remote: r}}).JobHandler()
			deadline := time.Now().Add(5 * time.Second)

			for job.Active() {
				busy, err := handler.Step(ctx, job)
				if name == "edited" {
					if err == nil || !strings.Contains(err.Error(), "destination already contains server data") {
						t.Fatalf("edited target prepare: %v", err)
					}

					if got := read(target.ServerID, "eula.txt"); got != "custom rules" {
						t.Fatalf("edited target changed: %q", got)
					}

					return
				}

				if err != nil {
					t.Fatal(err)
				}

				if time.Now().After(deadline) {
					t.Fatalf("copy stalled at %s", job.Step)
				}

				if busy {
					time.Sleep(time.Millisecond)
				}

				if err := db.ORM().Take(&job, "id = ?", job.ID).Error; err != nil {
					t.Fatal(err)
				}
			}

			if job.Status != model.JobCompleted || read(target.ServerID, "save") != "source world" {
				t.Fatal("copy did not restore the original world", job.Status)
			}
		})
	}
}
