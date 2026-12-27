package runtime

import (
	"campfire/internal/shared/model"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fileTestManager(t *testing.T) (*Manager, model.Deployment) {
	t.Helper()

	d := runtimeFixture()
	m := newTestManager(context.Background(), t.TempDir())
	m.Docker = &fakeDocker{states: make(map[string]string)}
	m.FileOwner = func(*os.File, string) error { return nil }
	t.Cleanup(m.Close)

	if err := os.MkdirAll(filepath.Join(m.root(d.ServerID), "data"), 0700); err != nil {
		t.Fatal(err)
	}

	return m, d
}

func TestManagedFileLifecycleAndRevisions(t *testing.T) {
	m, d := fileTestManager(t)
	m.Docker = &fakeDocker{states: map[string]string{container(d.ServerID): "running"}}

	call := func(q model.FileRequest) model.FileResult {
		t.Helper()

		q.ServerID = d.ServerID

		result, err := m.Files(context.Background(), d, q)
		if err != nil {
			t.Fatal(err)
		}

		return result
	}
	call(model.FileRequest{Operation: "mkdir", Path: "config"})

	binary := []byte{0, 1, 2, 255, 10}
	saved := call(model.FileRequest{Operation: "write", Path: "config/data.bin", Data: binary, Revision: "absent"})

	read := call(model.FileRequest{Operation: "read", Path: "config/data.bin"})
	if string(read.Data) != string(binary) || saved.Revision != read.Revision {
		t.Fatal("binary transfer or revision mismatch")
	}

	result := call(model.FileRequest{Operation: "list", Path: "."})
	if len(result.Entries) != 1 || result.Entries[0].Kind != "directory" {
		t.Fatal("directory listing mismatch")
	}

	updated := call(model.FileRequest{Operation: "write", Path: "config/data.bin", Data: []byte("changed"), Revision: read.Revision})
	if updated.Revision == read.Revision {
		t.Fatal("revision did not change")
	}

	_, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "write", Path: "config/data.bin", Data: []byte("stale"), Revision: read.Revision})

	var failure *model.FileError
	if !errors.As(err, &failure) || failure.Code != "file_conflict" {
		t.Fatalf("stale write: %v", err)
	}

	call(model.FileRequest{Operation: "rename", Path: "config/data.bin", Destination: "config/renamed.bin"})
	call(model.FileRequest{Operation: "delete", Path: "config/renamed.bin"})
	call(model.FileRequest{Operation: "delete", Path: "config"})
	call(model.FileRequest{Operation: "write", Path: "empty.txt", Data: []byte{}, Revision: "absent"})

	if result := call(model.FileRequest{Operation: "read", Path: "empty.txt"}); len(result.Data) != 0 {
		t.Fatal("empty file changed")
	}
}

func TestEditorWritePreservesChangesDuringStaging(t *testing.T) {
	for _, revision := range []string{"absent", ""} {
		m, d := fileTestManager(t)

		target := filepath.Join(m.root(d.ServerID), "data", "config.txt")
		if revision == "" {
			if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
		}

		m.FileOwner = func(*os.File, string) error {
			return os.WriteFile(target, []byte("concurrent edit"), 0600)
		}
		_, err := m.Files(t.Context(), d, model.FileRequest{
			ServerID: d.ServerID, Operation: model.FileOperationWrite, Path: "config.txt", Revision: revision, Data: []byte("replacement"),
		})

		var failure *model.FileError
		if !errors.As(err, &failure) || failure.Code != model.FileConflict {
			t.Fatalf("revision %q: expected a publication conflict, got %v", revision, err)
		}

		if data, err := os.ReadFile(target); err != nil || string(data) != "concurrent edit" {
			t.Fatalf("revision %q: lost concurrent edit: %q, %v", revision, data, err)
		}
	}
}

func TestManagedDeleteNonEmptyFolderDoesNotFollowSymlinks(t *testing.T) {
	m, d := fileTestManager(t)

	root := filepath.Join(m.root(d.ServerID), "data")
	if err := os.MkdirAll(filepath.Join(root, "world", "nested"), 0700); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"world/nested/save.dat", "world-other.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("saved"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	outside := t.TempDir()

	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(root, "world", "link")); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: "delete", Path: "world"}); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(root, "world")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("folder was not removed", err)
	}

	for _, name := range []string{secret, filepath.Join(root, "world-other.txt")} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal("deletion affected an unrelated file", name, err)
		}
	}
}

func TestManagedFilePermissions(t *testing.T) {
	m, d := fileTestManager(t)

	root := filepath.Join(m.root(d.ServerID), "data")
	if err := os.WriteFile(filepath.Join(root, "start.sh"), []byte("#!/bin/sh\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(root, "mods"), 0700); err != nil {
		t.Fatal(err)
	}

	child := filepath.Join(root, "mods", "example")
	if err := os.WriteFile(child, nil, 0600); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"start.sh", "mods"} {
		if _, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: "chmod", Path: name, Mode: 0755}); err != nil {
			t.Fatal(err)
		}

		info, err := os.Stat(filepath.Join(root, name))
		if err != nil || info.Mode().Perm() != 0755 {
			t.Fatal("permissions were not changed", info, err)
		}
	}

	if info, err := os.Stat(child); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("shallow chmod changed child", info, err)
	}

	if _, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationChmod, Path: "mods", Mode: 0750, Recursive: true}); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(child); err != nil || info.Mode().Perm() != 0750 {
		t.Fatal("recursive chmod missed child", info, err)
	}

	for _, q := range []model.FileRequest{
		{Operation: model.FileOperationChmod, Path: ".", Mode: 0755, Recursive: true},
		{Operation: "chmod", Path: "start.sh", Mode: 04755},
		{Operation: "chmod", Path: ".", Mode: 0755},
		{Operation: "chmod", Path: "../outside", Mode: 0755},
	} {
		q.ServerID = d.ServerID
		if _, err := m.Files(t.Context(), d, q); err == nil {
			t.Fatal("unsafe permission change accepted", q)
		}
	}

	if err := os.Symlink(filepath.Join(root, "start.sh"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: "chmod", Path: "link", Mode: 0644}); err == nil {
		t.Fatal("symlink permission change accepted")
	}
}

func TestManagedFileContainmentAndLimits(t *testing.T) {
	m, d := fileTestManager(t)
	root := filepath.Join(m.root(d.ServerID), "data")

	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	for _, q := range []model.FileRequest{{Operation: "read", Path: "../state.json"}, {Operation: "write", Path: "/tmp/outside", Revision: "absent"}, {Operation: "read", Path: "link"}, {Operation: "delete", Path: "."}, {Operation: "mkdir", Path: "bad\\name"}, {Operation: "rename", Path: "link", Destination: "moved"}, {Operation: "list", Path: "../"}} {
		q.ServerID = d.ServerID
		if _, err := m.Files(context.Background(), d, q); err == nil {
			t.Errorf("unsafe request accepted: %s %s", q.Operation, q.Path)
		}
	}

	if data, err := os.ReadFile(outside); err != nil || string(data) != "secret" {
		t.Fatal("outside file changed")
	}

	data := make([]byte, model.FileLimit+1)
	if err := os.WriteFile(filepath.Join(root, "large"), data, 0600); err != nil {
		t.Fatal(err)
	}

	_, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "read", Path: "large"})

	var failure *model.FileError
	if !errors.As(err, &failure) || failure.Code != "file_limit" {
		t.Fatalf("oversized read: %v", err)
	}

	_, err = m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: "write", Path: "large", Data: []byte("x")})
	if !errors.As(err, &failure) || failure.Code != model.FileLimitExceeded {
		t.Fatalf("unconditional edit bypassed editor size limit: %v", err)
	}

	d.Configuration.DiskMB = 1

	_, err = m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "write", Path: "new", Data: []byte("x"), Revision: "absent"})
	if !errors.As(err, &failure) || failure.Code != "file_limit" {
		t.Fatalf("disk capacity: %v", err)
	}
}

func TestManagedFileRunningAndBusyGuards(t *testing.T) {
	m, d := fileTestManager(t)

	docker, ok := m.Docker.(*fakeDocker)
	if !ok {
		t.Fatal("missing test Docker executor")
	}

	docker.states[container(d.ServerID)] = "running"
	if err := os.WriteFile(filepath.Join(m.root(d.ServerID), "data", "world"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "read", Path: "world"}); err != nil {
		t.Fatal("running read failed", err)
	}

	_, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "delete", Path: "world"})
	if err != nil {
		t.Fatalf("running mutation: %v", err)
	}

	entry, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	entry.Status.Busy = true
	entry.Status.FileSystemBusy = true

	if _, err := m.Files(context.Background(), d, model.FileRequest{ServerID: d.ServerID, Operation: "list", Path: "."}); err == nil || !strings.Contains(err.Error(), "operation") {
		t.Fatal("busy runtime allowed file access")
	}
}

func TestManagedFilesDuringBusyOperations(t *testing.T) {
	for _, tc := range []struct {
		action  model.ServerAction
		state   model.RuntimeState
		allowed bool
	}{
		{model.ServerActionStart, model.RuntimeStateStarting, true},
		{model.ServerActionStop, model.RuntimeStateStopping, true},
		{model.ServerActionRestart, model.RuntimeStateRestarting, true},
		{model.ServerActionKill, model.RuntimeStateStopping, true},
		{model.ServerActionInstall, model.RuntimeStateInstalling, false},
		{model.ServerActionUpdate, model.RuntimeStateUpdating, false},
		{model.ServerActionReinstall, model.RuntimeStateReinstalling, false},
		{model.ServerActionRestore, model.RuntimeStateStopped, false},
		{model.ServerActionDelete, model.RuntimeStateDeleting, false},
		{model.ServerActionTransfer, model.RuntimeStateStopped, false},
		{model.ServerActionBackup, model.RuntimeStateRunning, false},
		{"", model.RuntimeStateRunning, false},
	} {
		name := string(tc.action)
		if name == "" {
			name = "unspecified"
		}

		t.Run(name, func(t *testing.T) {
			m, d := fileTestManager(t)

			root := filepath.Join(m.root(d.ServerID), "data")
			if err := os.WriteFile(filepath.Join(root, "server.properties"), []byte("motd=Community server\n"), 0600); err != nil {
				t.Fatal(err)
			}

			e, err := m.load(d.ServerID)
			if err != nil {
				t.Fatal(err)
			}

			if tc.action.LocksFileSystem() == tc.allowed {
				t.Fatalf("incorrect filesystem locking policy for %s", name)
			}

			e.Status = model.RuntimeStatus{ServerID: d.ServerID, State: tc.state, Busy: true, FileSystemBusy: tc.action.LocksFileSystem(), Operation: tc.action, OperationState: model.OperationRunning}
			for _, request := range []model.FileRequest{
				{Operation: model.FileOperationList, Path: "."},
				{Operation: model.FileOperationRead, Path: "server.properties"},
				{Operation: model.FileOperationWrite, Path: "notes.txt", Data: []byte("Maintenance notes\n"), Revision: "absent"},
			} {
				request.ServerID = d.ServerID

				_, err := m.Files(t.Context(), d, request)
				if tc.allowed {
					if err != nil {
						t.Fatalf("%s during %s: %v", request.Operation, name, err)
					}
				} else {
					var failure *model.FileError
					if !errors.As(err, &failure) || failure.Code != model.FileBusy {
						t.Fatalf("%s during %s: expected file_busy, got %v", request.Operation, name, err)
					}
				}
			}

			if tc.allowed {
				data, err := os.ReadFile(filepath.Join(root, "notes.txt"))
				if err != nil || string(data) != "Maintenance notes\n" {
					t.Fatalf("file write did not persist: %q, %v", data, err)
				}
			}
		})
	}
}
