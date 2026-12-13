//go:build !production

package devspark

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"

	"golang.org/x/sys/unix"
)

func TestInterruptedHostPublicationReclaimed(t *testing.T) {
	const (
		child = "CAMPFIRE_TEST_INTERRUPT_HOST_PUBLICATION"
		body  = "published contents"
	)

	if os.Getenv(child) == "1" {
		root, err := os.OpenRoot(".")
		if err != nil {
			t.Fatal(err)
		}

		tmp, err := stageHostFile(root, body)
		if err != nil {
			t.Fatal(err)
		}

		// Abrupt exit after link but before normal cleanup. The game file
		// and the stage are two names for the same inode.
		if err := root.Link(tmp, "nested/game.jar"); err != nil {
			t.Fatal(err)
		}

		os.Exit(86)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInterruptedHostPublicationReclaimed$")

	cmd.Dir, cmd.Env = dir, append(os.Environ(), child+"=1")

	out, err := cmd.CombinedOutput()

	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 86 {
		t.Fatalf("interrupted writer: %v: %s", err, out)
	}

	// Both links share their modification time. Recovery must only unlink the stage.
	old := time.Now().Add(-2 * time.Hour)

	game := filepath.Join(dir, "nested", "game.jar")
	if err := os.Chtimes(game, old, old); err != nil {
		t.Fatal(err)
	}

	m := fileops.New(fileops.Host{})
	t.Cleanup(m.Close)

	d := model.Deployment{ServerID: "game"}
	if _, err := m.Files(t.Context(), d, dir, &fileops.State{}, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationList, Path: "."}); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "nested" {
		t.Fatalf("abandoned stage after recovery: %v, %v", entries, err)
	}

	if data, err := os.ReadFile(game); err != nil || string(data) != body {
		t.Fatalf("recovery changed published file: %q, %v", data, err)
	}
}

func TestInstallFileRetriesAfterPartialWrite(t *testing.T) {
	const child = "CAMPFIRE_TEST_LIMIT_INSTALL_FILE"

	body := strings.Repeat("game data", 1024)

	if os.Getenv(child) == "1" {
		// A process-wide file size limit gives us a genuine partial write and
		// EFBIG without changing the limits of the surrounding test runner.
		signal.Ignore(unix.SIGXFSZ)

		if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 1024, Max: 1024}); err != nil {
			t.Fatal(err)
		}

		root, err := os.OpenRoot(".")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()

		if err := installHostFile(root, "game.jar", body); !errors.Is(err, unix.EFBIG) {
			t.Fatalf("partial write: %v", err)
		}

		return
	}

	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInstallFileRetriesAfterPartialWrite$")

	cmd.Dir, cmd.Env = dir, append(os.Environ(), child+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("installer process: %v: %s", err, out)
	}

	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed install left files: %v, %v", entries, err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	if err := installHostFile(root, "game.jar", body); err != nil {
		t.Fatal(err)
	}

	if err := installHostFile(root, "game.jar", "replacement"); err != nil {
		t.Fatal(err)
	}

	if b, err := root.ReadFile("game.jar"); err != nil || string(b) != body {
		t.Fatalf("retry did not preserve complete original file: %d bytes, %v", len(b), err)
	}
}
