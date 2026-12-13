package runtime

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
)

type installerMarkerProbe struct {
	*fakeDocker
	statePath  string
	sawRestore bool
}

func (p *installerMarkerProbe) Run(ctx context.Context, input io.Reader, args ...string) (string, error) {
	if args[0] == "run" {
		var state entry

		data, err := os.ReadFile(p.statePath)
		if err != nil {
			return "", err
		}

		if err = json.Unmarshal(data, &state); err != nil {
			return "", err
		}

		p.sawRestore = state.InstallerCleanupPending && state.Status.Operation == model.ServerActionRestore
	}

	return p.fakeDocker.Run(ctx, input, args...)
}

func uploadManifest(d model.Deployment, mode model.BackupMode) backuparchive.Manifest {
	ember := model.Ember{ID: d.Configuration.EmberID, Schema: 1, Name: "Test game", Images: map[string]string{"default": d.Configuration.Image}, Startup: d.Ember.Startup, WorkDir: d.Ember.WorkDir, User: d.Ember.User, Variables: []model.Variable{{Name: "SECONDS", Default: "3600", Editable: true}}, Installer: d.Ember.Installer}
	configuration := model.ServerConfiguration{Name: "Test server", EmberID: ember.ID, Image: d.Configuration.Image, Variables: map[string]string{"SECONDS": "3600"}, CPULimit: 1, MemoryMB: 128}

	options := model.BackupOptions{Mode: mode, Definition: model.NewBackupDefinition(model.Server{ServerConfiguration: configuration}, ember)}
	if mode == model.BackupModeSavedata {
		options.Paths = []model.SavedataPath{{Path: "world", Required: true}}
	}

	return backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: options}
}

func TestPortableUploadTreePublication(t *testing.T) {
	for _, tc := range []struct {
		name    string
		members []string
		valid   bool
	}{
		{"file first", []string{"world", "world/region/save"}, false},
		{"descendant first", []string{"world/region/save", "world"}, false},
		{"directory first", []string{"world/", "world/region/save"}, true},
		{"directory last", []string{"world/region/save", "world/"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, d := fileTestManager(t)

			metadata, err := json.Marshal(uploadManifest(d, model.BackupModeSavedata))
			if err != nil {
				t.Fatal(err)
			}

			var data bytes.Buffer

			z := gzip.NewWriter(&data)
			w := tar.NewWriter(z)

			for _, name := range append([]string{model.BackupMetadataName}, tc.members...) {
				header := tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600}
				content := []byte("saved world")

				switch {
				case name == model.BackupMetadataName:
					content = metadata
				case strings.HasSuffix(name, "/"):
					header.Typeflag = tar.TypeDir
					content = nil
				}

				header.Size = int64(len(content))
				if err := w.WriteHeader(&header); err != nil {
					t.Fatal(err)
				}

				if _, err := w.Write(content); err != nil {
					t.Fatal(err)
				}
			}

			if err := w.Close(); err != nil {
				t.Fatal(err)
			}

			if err := z.Close(); err != nil {
				t.Fatal(err)
			}

			name := model.BackupModeSavedata.ArchiveName("tree")
			call := func(q model.FileRequest) (model.FileResult, error) {
				q.ServerID, q.Path = d.ServerID, name
				return m.Files(t.Context(), d, q)
			}

			begun, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Size: int64(data.Len())})
			if err != nil {
				t.Fatal(err)
			}

			if _, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadChunk, UploadID: begun.UploadID, Data: data.Bytes()}); err != nil {
				t.Fatal(err)
			}

			_, err = call(model.FileRequest{Operation: model.FileOperationBackupUploadCommit, UploadID: begun.UploadID})
			published := filepath.Join(m.root(d.ServerID), "backups", name)

			if !tc.valid {
				if err == nil {
					t.Fatal("published a file as its descendant's directory")
				}

				if _, err := os.Stat(published); !os.IsNotExist(err) {
					t.Fatalf("invalid tree reached backup directory: %v", err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			archive, err := os.ReadFile(published)
			if err != nil {
				t.Fatal(err)
			}

			dir := t.TempDir()
			if err := extractBackup(t.Context(), bytes.NewReader(archive), dir, backupBytes, int64(len(archive)), nil); err != nil {
				t.Fatal(err)
			}

			if got, err := os.ReadFile(filepath.Join(dir, "world/region/save")); err != nil || string(got) != "saved world" {
				t.Fatalf("restored save: %q, %v", got, err)
			}
		})
	}
}

func TestImportedPortableBackupRestoresUninstalledServer(t *testing.T) {
	for _, mode := range []model.BackupMode{model.BackupModeFull, model.BackupModeSavedata} {
		t.Run(string(mode), func(t *testing.T) {
			m, d := fileTestManager(t)
			m.Ownership = func(string, string) error { return nil }

			metadata, err := json.Marshal(uploadManifest(d, mode))
			if err != nil {
				t.Fatal(err)
			}

			// The tar contains the save file but no explicit header for its root.
			data, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata), "world/save.dat": "saved world"}, time.Now())
			if err != nil {
				t.Fatal(err)
			}

			name := mode.ArchiveName("imported")
			call := func(q model.FileRequest) model.FileResult {
				t.Helper()

				q.ServerID = d.ServerID

				result, err := m.Files(t.Context(), d, q)
				if err != nil {
					t.Fatal(err)
				}

				return result
			}
			begun := call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: name, Size: int64(len(data))})
			call(model.FileRequest{Operation: model.FileOperationBackupUploadChunk, Path: name, UploadID: begun.UploadID, Data: data})

			if err := m.CanUpdate(); err == nil {
				t.Fatal("update allowed after chunk acknowledgement but before backup publication")
			}

			call(model.FileRequest{Operation: model.FileOperationBackupUploadCommit, Path: name, UploadID: begun.UploadID})

			if err := m.CanUpdate(); err != nil {
				t.Fatal("published backup still blocks update:", err)
			}

			listed := call(model.FileRequest{Operation: model.FileOperationBackupList})
			if len(listed.Entries) != 1 || !listed.Entries[0].Portable {
				t.Fatal("import missing from portable catalog", listed)
			}

			e, err := m.load(d.ServerID)
			if err != nil {
				t.Fatal(err)
			}

			e.mu.Lock()
			e.UpdateIncomplete = true
			e.mu.Unlock()

			transport, ok := m.Docker.(*fakeDocker)
			if !ok {
				t.Fatal("expected fake Docker transport")
			}

			probe := &installerMarkerProbe{fakeDocker: transport, statePath: filepath.Join(m.root(d.ServerID), "state.json")}

			m.Docker = probe
			if mode == model.BackupModeSavedata {
				denied := awaitBackup(t, m, d, model.RuntimeRequest{Action: model.ServerActionRestore, OperationID: "partial", Content: name})
				if !denied.UpdateIncomplete || denied.Error == "" || probe.sawRestore {
					t.Fatal("save-data restore repaired partial installation", denied)
				}

				e.mu.Lock()
				e.UpdateIncomplete = false
				e.mu.Unlock()
			}

			status := awaitBackup(t, m, d, model.RuntimeRequest{Action: model.ServerActionRestore, OperationID: "restore", Content: name})
			if status.UpdateIncomplete || probe.sawRestore != (mode == model.BackupModeSavedata) {
				t.Fatal("wrong recovery state", status, probe.sawRestore)
			}

			if status.Error != "" || status.State != model.RuntimeStateStopped {
				t.Fatal("fresh restore failed", status)
			}

			saved, err := os.ReadFile(filepath.Join(m.root(d.ServerID), "data/world/save.dat"))
			if err != nil || !bytes.Equal(saved, []byte("saved world")) {
				t.Fatal("world not restored", err)
			}

			docker := probe.fakeDocker

			docker.mu.Lock()

			installed := false
			for _, args := range docker.calls {
				installed = installed || strings.Contains(strings.Join(args, " "), "-install")
			}
			docker.mu.Unlock()

			if installed != (mode == model.BackupModeSavedata) {
				t.Fatal("wrong installer behavior", mode, installed)
			}

			e.mu.Lock()
			installed = e.Installed
			e.mu.Unlock()

			if !installed {
				t.Fatal("restored server not marked installed")
			}

			if mode == model.BackupModeFull {
				if s := awaitOperation(t, m, d, "start", "after-rollback"); s.Error != "" || s.State != model.RuntimeStateRunning {
					t.Fatal("restored installation cannot start", s)
				}
			}

			if _, err := os.Stat(filepath.Join(m.root(d.ServerID), "data", model.BackupMetadataName)); !os.IsNotExist(err) {
				t.Fatal("portable secrets were extracted into game data", err)
			}
		})
	}
}
