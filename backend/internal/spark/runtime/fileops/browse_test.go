package fileops

import (
	"campfire/internal/shared/model"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWideFolderRevealsBeyondWindow(t *testing.T) {
	dir := t.TempDir()
	for i := range model.FileListingLimit + 1 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	names, err := f.Readdirnames(-1)
	_ = f.Close()

	if err != nil {
		t.Fatal(err)
	}

	target := names[len(names)-1]

	m := New(Host{})
	defer m.Close()

	q := model.FileRequest{ServerID: "game", Operation: model.FileOperationList, Path: ".", Browse: &model.FileBrowseOptions{Reveal: target}}
	d := model.Deployment{ServerID: "game"}

	result, err := m.Files(t.Context(), d, dir, &State{}, q)
	if err != nil || !result.Incomplete || len(result.Entries) != model.FileListingLimit || !slices.ContainsFunc(result.Entries, func(e model.FileEntry) bool { return e.Name == target }) {
		t.Fatal("missing reveal in bounded listing", err)
	}

	q.Browse = nil
	if _, err := m.Files(t.Context(), d, dir, &State{}, q); err == nil {
		t.Fatal("non-browser client got a silent partial listing")
	}
}

func TestBrowseAndSearchShareAbsoluteDepth(t *testing.T) {
	dir := t.TempDir()

	at := strings.TrimSuffix(strings.Repeat("d/", model.MaxFolderDepth), "/")
	if err := os.MkdirAll(filepath.Join(dir, at, "deeper"), 0700); err != nil {
		t.Fatal(err)
	}

	for _, folder := range []string{at, at + "/deeper"} {
		if err := os.WriteFile(filepath.Join(dir, folder, "hit"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	m := New(Host{})
	defer m.Close()

	d := model.Deployment{ServerID: "game"}

	for _, q := range []model.FileRequest{{Operation: model.FileOperationSearch, Query: "hit"}, {Operation: model.FileOperationList, Browse: &model.FileBrowseOptions{}}} {
		q.Path = at
		q.ServerID = d.ServerID

		result, err := m.Files(t.Context(), d, dir, &State{}, q)
		if err != nil || !result.Incomplete || len(result.Entries) != 1 || result.Entries[0].Name != "hit" {
			t.Fatal(q.Operation, result, err)
		}

		q.Path += "/deeper"
		if _, err := m.Files(t.Context(), d, dir, &State{}, q); err == nil {
			t.Fatal("navigation reset depth budget", q.Operation)
		}
	}
}
