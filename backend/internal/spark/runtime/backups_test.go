package runtime

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func awaitBackup(t *testing.T, m *Manager, d model.Deployment, q model.RuntimeRequest) model.RuntimeStatus {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	q.ServerID = d.ServerID

	status, err := m.Execute(ctx, d, q)
	if err != nil {
		t.Fatal(err)
	}

	for status.Busy {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}

		status, err = m.Execute(ctx, d, model.RuntimeRequest{ServerID: d.ServerID, Action: "status"})
		if err != nil {
			t.Fatal(err)
		}
	}

	return status
}

func TestExtractBackupMakesMigratedWorldWritable(t *testing.T) {
	var data bytes.Buffer

	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)

	for _, header := range []*tar.Header{
		{Name: "worlds_local/", Typeflag: tar.TypeDir, Mode: 0500, Uid: 2000, Gid: 3000},
		{Name: "worlds_local/test-world/", Typeflag: tar.TypeDir, Mode: 0},
		{Name: "worlds_local/test-world/world.chunk", Typeflag: tar.TypeReg, Mode: 0444},
		{Name: "start.sh", Typeflag: tar.TypeReg, Mode: 04755},
	} {
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}

	volume := t.TempDir()
	if err := extractBackup(t.Context(), &data, volume, backupBytes, int64(data.Len()), nil); err != nil {
		t.Fatal(err)
	}

	for name, mode := range map[string]os.FileMode{
		"worlds_local":                        0700,
		"worlds_local/test-world":             0700,
		"worlds_local/test-world/world.chunk": 0600,
		"start.sh":                            0700,
	} {
		info, err := os.Stat(filepath.Join(volume, name))
		if err != nil || info.Mode().Perm() != mode || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			t.Fatal("backup did not normalize permissions", name, info, err)
		}
	}

	for _, name := range []string{"world.chunk", "new.chunk"} {
		if err := os.WriteFile(filepath.Join(volume, "worlds_local/test-world", name), []byte("saved world"), 0600); err != nil {
			t.Fatal("restored world could not be saved", err)
		}
	}
}

func TestUnlimitedRestoreWithoutQuotaSupport(t *testing.T) {
	m, d := fileTestManager(t)
	m.Quota = nil
	m.Ownership = func(string, string) error { return nil }
	d.Configuration.DiskMB = 0

	if status := awaitOperation(t, m, d, "install", "install"); status.Error != "" {
		t.Fatal(status.Error)
	}

	file := filepath.Join(m.root(d.ServerID), "data", "world")
	if err := os.WriteFile(file, []byte("saved world"), 0600); err != nil {
		t.Fatal(err)
	}

	if status := awaitOperation(t, m, d, "backup", "snapshot"); status.Error != "" {
		t.Fatal(status.Error)
	}

	if err := os.WriteFile(file, []byte("changed world"), 0600); err != nil {
		t.Fatal(err)
	}

	status := awaitBackup(t, m, d, model.RuntimeRequest{Action: "restore", OperationID: "restore", Content: "full-snapshot.tar.gz"})
	if status.Error != "" || status.DiskQuotaEnforced {
		t.Fatal("unlimited restore failed or claimed enforcement", status)
	}

	data, err := os.ReadFile(file)
	if err != nil || string(data) != "saved world" {
		t.Fatal("unlimited world was not restored", string(data), err)
	}
}

func TestBackupRoundTripChunksAndDeletion(t *testing.T) {
	m, d := fileTestManager(t)
	m.Ownership = func(string, string) error { return nil }

	if status := awaitOperation(t, m, d, "install", "install"); status.Error != "" {
		t.Fatal(status.Error)
	}

	volume := filepath.Join(m.root(d.ServerID), "data")

	original := bytes.Repeat([]byte("saved world\x00\xff"), 1024)
	if err := os.WriteFile(filepath.Join(volume, "world"), original, 0640); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(volume, "config"), 0750); err != nil {
		t.Fatal(err)
	}

	if status := awaitOperation(t, m, d, "backup", "snapshot"); status.Error != "" {
		t.Fatal(status.Error)
	}

	// Duplicate submission must not publish a second archive.
	awaitOperation(t, m, d, "backup", "snapshot")

	listed, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "backup.list"})
	if err != nil || len(listed.Entries) != 1 || listed.Entries[0].Name != "full-snapshot.tar.gz" {
		t.Fatalf("backup list: %+v %v", listed, err)
	}

	chunk, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "backup.read", Path: "full-snapshot.tar.gz"})
	if err != nil || chunk.Size != int64(len(chunk.Data)) {
		t.Fatalf("backup read: %v", err)
	}

	if err := extractBackup(context.Background(), bytes.NewReader(chunk.Data), t.TempDir(), backupBytes, int64(len(chunk.Data)), nil); err != nil {
		t.Fatal("download is not a valid archive", err)
	}

	if err := os.WriteFile(filepath.Join(volume, "world"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(volume, "extra"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	status := awaitBackup(t, m, d, model.RuntimeRequest{Action: "restore", OperationID: "restore", Content: "full-snapshot.tar.gz"})
	if status.Error != "" || status.State != "stopped" {
		t.Fatalf("restore: %+v", status)
	}

	data, err := os.ReadFile(filepath.Join(volume, "world"))
	if err != nil || !bytes.Equal(data, original) {
		t.Fatal("world was not restored", err)
	}

	if _, err := os.Stat(filepath.Join(volume, "extra")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("restore retained a file absent from the snapshot")
	}

	for name, mode := range map[string]os.FileMode{"world": 0600, "config": 0700} {
		info, err := os.Stat(filepath.Join(volume, name))
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("restored permissions for %s: %v", name, err)
		}
	}

	// Archive chunks must remain bounded even when the archive exceeds one frame.
	large := bytes.Repeat([]byte{42}, model.FileLimit+37)
	if err := os.WriteFile(filepath.Join(m.root(d.ServerID), "backups", "large.tar.gz"), large, 0600); err != nil {
		t.Fatal(err)
	}

	first, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "backup.read", Path: "large.tar.gz"})
	if err != nil || len(first.Data) != model.FileLimit || first.Size != int64(len(large)) {
		t.Fatal("first download chunk", err)
	}

	last, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "backup.read", Path: "large.tar.gz", Offset: model.FileLimit})
	if err != nil || len(last.Data) != 37 {
		t.Fatal("last download chunk", err)
	}

	if _, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationBackupUploadBegin, Path: "full-incomplete.tar.gz", Size: 10}); err != nil {
		t.Fatal(err)
	}

	if status := awaitOperation(t, m, d, "delete", "delete"); status.Error != "" {
		t.Fatal(status.Error)
	}

	entries, err := os.ReadDir(filepath.Join(m.root(d.ServerID), "backups"))
	if err != nil {
		t.Fatal(err)
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), backupUploadPrefix) {
			t.Fatal("deletion retained an incomplete upload", entry.Name())
		}
	}

	preserved, err := os.ReadFile(filepath.Join(m.root(d.ServerID), "backups", "large.tar.gz"))
	if err != nil || !bytes.Equal(preserved, large) {
		t.Fatal("server deletion lost backup bytes", err)
	}

	if status := awaitOperation(t, m, d, "delete", "delete-again"); status.Error != "" {
		t.Fatal(status.Error)
	}

	preserved, err = os.ReadFile(filepath.Join(m.root(d.ServerID), "backups", "large.tar.gz"))
	if err != nil || !bytes.Equal(preserved, large) {
		t.Fatal("delete retry lost backup bytes", err)
	}
}

func testArchive(t *testing.T, headers []*tar.Header) []byte {
	t.Helper()

	var buffer bytes.Buffer

	compressed := gzip.NewWriter(&buffer)

	archive := tar.NewWriter(compressed)
	for _, header := range headers {
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if header.Typeflag == tar.TypeReg {
			if _, err := io.CopyN(archive, bytes.NewReader(bytes.Repeat([]byte("x"), int(header.Size))), header.Size); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func TestBackupRejectsUnsafeArchivesAndPreservesWorld(t *testing.T) {
	valid := testArchive(t, []*tar.Header{{Name: "world", Typeflag: tar.TypeReg, Size: 4, Mode: 0600}})
	corrupt := append([]byte(nil), valid...)
	corrupt[len(corrupt)-8] ^= 0xff

	cases := map[string][]byte{
		"checksum":  corrupt,
		"truncated": valid[:len(valid)-5],
		"traversal": testArchive(t, []*tar.Header{{Name: "../outside", Typeflag: tar.TypeReg}}),
		"absolute":  testArchive(t, []*tar.Header{{Name: "/outside", Typeflag: tar.TypeReg}}),
		"symlink":   testArchive(t, []*tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../outside"}}),
		"hardlink":  testArchive(t, []*tar.Header{{Name: "link", Typeflag: tar.TypeLink, Linkname: "world"}}),
		"fifo":      testArchive(t, []*tar.Header{{Name: "pipe", Typeflag: tar.TypeFifo}}),
		"duplicate": testArchive(t, []*tar.Header{{Name: "world", Typeflag: tar.TypeReg}, {Name: "world", Typeflag: tar.TypeReg}}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			m, d := fileTestManager(t)
			m.Ownership = func(string, string) error { return nil }
			awaitOperation(t, m, d, "install", "install")

			world := filepath.Join(m.root(d.ServerID), "data", "world")
			if err := os.WriteFile(world, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}

			directory := filepath.Join(m.root(d.ServerID), "backups")
			if err := os.MkdirAll(directory, 0700); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(directory, "bad.tar.gz"), data, 0600); err != nil {
				t.Fatal(err)
			}

			status := awaitBackup(t, m, d, model.RuntimeRequest{Action: "restore", OperationID: "restore", Content: "bad.tar.gz"})
			if status.Error == "" {
				t.Fatal("unsafe archive accepted")
			}

			current, err := os.ReadFile(world)
			if err != nil || string(current) != "original" {
				t.Fatal("failed restore changed the world", err)
			}
		})
	}

	if err := extractBackup(context.Background(), bytes.NewReader(valid), t.TempDir(), 3, int64(len(valid)), nil); err == nil {
		t.Fatal("expanded archive size limit ignored")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := extractBackup(ctx, bytes.NewReader(valid), t.TempDir(), backupBytes, int64(len(valid)), nil); err == nil {
		t.Fatal("cancelled extraction succeeded")
	}
}

func TestBackupGuardsAndOwnershipFailure(t *testing.T) {
	m, d := fileTestManager(t)
	m.Ownership = func(string, string) error { return nil }
	awaitOperation(t, m, d, "install", "install")
	awaitOperation(t, m, d, "backup", "snapshot")
	awaitOperation(t, m, d, "start", "start")

	if _, err := m.Execute(context.Background(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionRestore, OperationID: "blocked", Content: "full-snapshot.tar.gz"}); err == nil {
		t.Fatal("restore accepted a running server")
	}

	awaitOperation(t, m, d, "stop", "stop")

	world := filepath.Join(m.root(d.ServerID), "data", "current")
	if err := os.WriteFile(world, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}

	m.Ownership = func(string, string) error { return errors.New("ownership failed") }
	if status := awaitBackup(t, m, d, model.RuntimeRequest{Action: "restore", OperationID: "restore", Content: "full-snapshot.tar.gz"}); status.Error == "" {
		t.Fatal("ownership failure ignored")
	}

	if data, err := os.ReadFile(world); err != nil || string(data) != "preserve" {
		t.Fatal("ownership failure changed world", err)
	}

	m.Ownership = func(string, string) error { return nil }

	m.Docker = backupRemoveFailure{m.Docker}
	if status := awaitBackup(t, m, d, model.RuntimeRequest{Action: "restore", OperationID: "remove-failure", Content: "full-snapshot.tar.gz"}); status.Error == "" {
		t.Fatal("container removal failure ignored")
	}

	if data, err := os.ReadFile(world); err != nil || string(data) != "preserve" {
		t.Fatal("container removal failure changed world", err)
	}

	for _, name := range []string{"../snapshot.tar.gz", "/snapshot.tar.gz", "snapshot", "a\\b.tar.gz"} {
		if _, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "backup.read", Path: name}); err == nil {
			t.Fatal("unsafe backup name accepted", name)
		}
	}

	if err := os.Symlink(world, filepath.Join(m.root(d.ServerID), "backups", "link.tar.gz")); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "backup.read", Path: "link.tar.gz"}); err == nil {
		t.Fatal("backup symlink followed")
	}

	if err := os.Symlink(world, filepath.Join(m.root(d.ServerID), "data", "link")); err != nil {
		t.Fatal(err)
	}

	if status := awaitOperation(t, m, d, "backup", "unsafe"); status.Error == "" {
		t.Fatal("backup of a symlink succeeded")
	}

	if _, err := os.Stat(filepath.Join(m.root(d.ServerID), "backups", "full-unsafe.tar.gz")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed backup was published")
	}
}

type backupRemoveFailure struct{ Executor }

func (d backupRemoveFailure) Run(ctx context.Context, input io.Reader, args ...string) (string, error) {
	if args[0] == "rm" {
		return "", errors.New("container removal failed")
	}

	return d.Executor.Run(ctx, input, args...)
}

func TestInterruptedRestoreBlocksStartAfterRestart(t *testing.T) {
	m, d := fileTestManager(t)
	m.Ownership = func(string, string) error { return nil }
	awaitOperation(t, m, d, "install", "install")

	// Simulate a process exit between preserving the original and publishing the stage.
	stage := filepath.Join(m.root(d.ServerID), ".restore-pending")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(filepath.Join(m.root(d.ServerID), "data"), filepath.Join(m.root(d.ServerID), "restore-previous")); err != nil {
		t.Fatal(err)
	}

	m.Close()

	restarted := newTestManager(context.Background(), m.Directory)
	restarted.Docker = m.Docker
	restarted.Ownership = m.Ownership
	t.Cleanup(restarted.Close)

	status := awaitOperation(t, restarted, d, "start", "blocked-start")
	if status.Error == "" {
		t.Fatal("interrupted restore started a server with missing game data")
	}

	if _, err := os.Stat(filepath.Join(m.root(d.ServerID), "restore-previous")); err != nil {
		t.Fatal("original data was lost", err)
	}

	if _, err := os.Stat(stage); err != nil {
		t.Fatal("pending replacement was lost", err)
	}

	if _, err := os.Stat(filepath.Join(m.root(d.ServerID), "data")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("start created replacement game data before recovery")
	}

	if status := awaitOperation(t, restarted, d, "delete", "delete"); status.Error != "" {
		t.Fatal(status.Error)
	}

	if _, err := os.Stat(filepath.Join(m.root(d.ServerID), "restore-previous")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("explicit server deletion retained previous game data")
	}

	if _, err := os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("explicit server deletion retained staged game data")
	}
}

func TestCommittedRestoreRecoversInstalledStateAfterRestart(t *testing.T) {
	for _, previousPresent := range []bool{true, false} {
		t.Run(fmt.Sprint("previous-", previousPresent), func(t *testing.T) {
			m, d := fileTestManager(t)
			m.Ownership = func(string, string) error { return nil }
			awaitOperation(t, m, d, "install", "install")

			e, err := m.load(d.ServerID)
			if err != nil {
				t.Fatal(err)
			}

			e.mu.Lock()
			e.Installed = false
			e.UpdateIncomplete = true
			e.Status.Operation = model.ServerActionRestore
			e.Status.Busy = true
			err = m.persist(d.ServerID, e)
			e.mu.Unlock()

			if err != nil {
				t.Fatal(err)
			}

			root := m.root(d.ServerID)
			if previousPresent {
				if err := os.Mkdir(filepath.Join(root, "restore-previous"), 0700); err != nil {
					t.Fatal(err)
				}
			}

			if err := writeAtomic(filepath.Join(root, restoreCommitMarker), []byte(model.BackupModeFull), 0600); err != nil {
				t.Fatal(err)
			}

			m.Close()
			restarted := newTestManager(context.Background(), m.Directory)
			restarted.Docker = m.Docker
			t.Cleanup(restarted.Close)

			status, err := restarted.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
			if err != nil || status.State != model.RuntimeStateStopped {
				t.Fatal("committed restoration reverted to not installed", status, err)
			}

			for _, name := range []string{"restore-previous", restoreCommitMarker} {
				if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("restoration recovery did not finish cleanup", name, err)
				}
			}

			data, err := os.ReadFile(filepath.Join(root, "state.json"))

			var persisted entry
			if err != nil || json.Unmarshal(data, &persisted) != nil || !persisted.Installed || persisted.UpdateIncomplete {
				t.Fatal("recovered installed state was not persisted", err)
			}
		})
	}
}
