package fileops

import (
	"campfire/internal/shared/model"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestChmodTreeScope(t *testing.T) {
	d := t.TempDir()

	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	for _, dir := range []string{"tree/sub", "tree/.campfire-upload-hidden", "outside"} {
		if err := root.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	for _, file := range []string{"tree/sub/game", "tree/.campfire-upload-hidden/private", "outside/game"} {
		if err := root.WriteFile(file, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	if err := root.Symlink("../outside", "tree/link"); err != nil {
		t.Fatal(err)
	}

	if err := root.Link("outside/game", "tree/hard"); err != nil {
		t.Fatal(err)
	}

	if err := unix.Mkfifo(filepath.Join(d, "tree/pipe"), 0600); err != nil {
		t.Fatal(err)
	}

	q := model.FileRequest{Mode: 0751, Path: "tree"}
	if err := chmodTree(t.Context(), root, q); err != nil {
		t.Fatal(err)
	}

	for p, want := range map[string]os.FileMode{"tree": 0751, "tree/sub": 0751, "tree/sub/game": 0751, "tree/.campfire-upload-hidden/private": 0600, "outside": 0700, "outside/game": 0600, "tree/pipe": 0600} {
		st, err := root.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Fatal(p, st, err)
		}
	}

	for _, p := range []string{"tree/link", "tree/link/game", "tree/sub/game"} {
		q.Path = p
		if err := chmodTree(t.Context(), root, q); err == nil {
			t.Fatal("accepted invalid selection", p)
		}
	}
}

func TestChmodTreeBudgetDoesNotChangeParentOnFailure(t *testing.T) {
	d := t.TempDir()

	f, err := os.Open(d)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	if err := os.WriteFile(filepath.Join(d, "x"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}

	remaining := 0
	if err := chmodDirectory(t.Context(), f, "directory", 0755, &remaining); err == nil {
		t.Fatal("entry budget ignored")
	}

	after, err := f.Stat()
	if err != nil || st.Mode() != after.Mode() {
		t.Fatal("parent changed after budget failure", after, err)
	}
}
