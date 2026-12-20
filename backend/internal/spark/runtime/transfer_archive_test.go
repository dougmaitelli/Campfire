package runtime

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func TestTransferRetiresInterruptedStageWithLockedDirectory(t *testing.T) {
	parent := t.TempDir()
	stage := filepath.Join(parent, ".transfer-stage-job-interrupted")

	locked := filepath.Join(stage, "data", "locked")
	if err := os.MkdirAll(locked, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(locked, "save"), []byte("partial"), 0000); err != nil {
		t.Fatal(err)
	}

	outside := filepath.Join(parent, "keep")
	if err := os.Mkdir(outside, 0750); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(outside, "marker")
	if err := os.WriteFile(marker, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(locked, "link")); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(locked, 0000); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(locked, 0700) })

	if err := (&Manager{}).removeTransferStage(t.Context(), stage); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted import stage remains: %v", err)
	}

	if data, err := os.ReadFile(marker); err != nil || string(data) != "unrelated" {
		t.Fatalf("retiring the stage disturbed linked data: %q, %v", data, err)
	}
}

// Keep each component below filesystem limits, and exercise bytes rather than rune counts.
func transferGamePathOfSize(size int) string {
	dirs := strings.Repeat(strings.Repeat("é", 125)+"/", 4)

	return dirs + strings.Repeat("s", size-len(dirs))
}

func TestTransferArchiveGamePathLimits(t *testing.T) {
	for _, size := range []int{1019, 1020, 1024, 1025} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			directory := t.TempDir()
			relative := transferGamePathOfSize(size)

			root, err := os.OpenRoot(directory)
			if err != nil {
				t.Fatal(err)
			}

			defer func() { _ = root.Close() }()

			name := filepath.Join("data", relative)
			if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
				t.Fatal(err)
			}

			if err := root.WriteFile(name, []byte("game save"), 0600); err != nil {
				t.Fatal(err)
			}

			var encoded bytes.Buffer

			deployment := model.Deployment{ServerID: "server"}
			deployment.Configuration.EmberID = "ember"
			// Migration supplies original modes to this same encoder.
			modes := map[string]uint32{relative: 0640}

			err = encodeTransfer(t.Context(), &transferWriter{Writer: &encoded}, directory, deployment, "transfer", true, modes)
			if size > 1024 {
				if err == nil {
					t.Fatal("export accepted an overlong game path")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			target := t.TempDir()
			if _, err := extractTransfer(t.Context(), &encoded, target, deployment, "transfer", 0); err != nil {
				t.Fatal(err)
			}

			extracted, err := os.OpenRoot(target)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = extracted.Close() }()

			if got, err := extracted.ReadFile(name); err != nil || string(got) != "game save" {
				t.Fatalf("extracted save: %q, %v", got, err)
			}

			info, err := extracted.Stat(name)
			if err != nil {
				t.Fatal(err)
			}

			if got := info.Mode().Perm(); got != 0640 {
				t.Fatalf("extracted mode = %o, want 640", got)
			}
		})
	}
}

func TestTransferArchiveRejectsUnsafeEntries(t *testing.T) {
	for _, test := range []struct {
		name          string
		header        tar.Header
		duplicate     bool
		wrongIdentity bool
	}{
		{name: "traversal", header: tar.Header{Name: "data/../../escape", Typeflag: tar.TypeReg}},
		{name: "absolute", header: tar.Header{Name: "/data/escape", Typeflag: tar.TypeReg}},
		{name: "overlong game path", header: tar.Header{Name: "data/" + transferGamePathOfSize(1025), Typeflag: tar.TypeReg}},
		{name: "empty component", header: tar.Header{Name: "data//save", Typeflag: tar.TypeReg}},
		{name: "dot component", header: tar.Header{Name: "data/./save", Typeflag: tar.TypeReg}},
		{name: "reserved component", header: tar.Header{Name: "data/.campfire-build-pending/save", Typeflag: tar.TypeReg}},
		{name: "backslash", header: tar.Header{Name: `data/world\save`, Typeflag: tar.TypeReg}},
		{name: "lookalike namespace", header: tar.Header{Name: "database/save", Typeflag: tar.TypeReg}},
		{name: "malformed root", header: tar.Header{Name: "data//", Typeflag: tar.TypeDir}},
		{name: "regular root", header: tar.Header{Name: "data", Typeflag: tar.TypeReg}},
		{name: "invalid backup", header: tar.Header{Name: "backups/world/save", Typeflag: tar.TypeReg}},
		{name: "symlink", header: tar.Header{Name: "data/link", Typeflag: tar.TypeSymlink, Linkname: "../../escape"}},
		{name: "hardlink", header: tar.Header{Name: "data/link", Typeflag: tar.TypeLink, Linkname: "data/file"}},
		{name: "device", header: tar.Header{Name: "data/device", Typeflag: tar.TypeChar}},
		{name: "outside namespace", header: tar.Header{Name: "state.json", Typeflag: tar.TypeReg}},
		{name: "duplicate", header: tar.Header{Name: "data/file", Typeflag: tar.TypeReg}, duplicate: true},
		{name: "identity", header: tar.Header{Name: "data/file", Typeflag: tar.TypeReg}, wrongIdentity: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var buffer bytes.Buffer

			compressed := gzip.NewWriter(&buffer)
			archive := tar.NewWriter(compressed)

			manifest := transferManifest{Version: 1, ID: "transfer", ServerID: "server", EmberID: "ember"}
			if test.wrongIdentity {
				manifest.ServerID = "other"
			}

			body, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}

			if err := archive.WriteHeader(&tar.Header{Name: "manifest.json", Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
				t.Fatal(err)
			}

			if _, err := archive.Write(body); err != nil {
				t.Fatal(err)
			}

			if err := archive.WriteHeader(&test.header); err != nil {
				t.Fatal(err)
			}

			if test.duplicate {
				if err := archive.WriteHeader(&test.header); err != nil {
					t.Fatal(err)
				}
			}

			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}

			if err := compressed.Close(); err != nil {
				t.Fatal(err)
			}

			deployment := model.Deployment{ServerID: "server"}
			deployment.Configuration.EmberID = "ember"

			deployment.Configuration.DiskMB = 1
			if _, err := extractTransfer(context.Background(), &buffer, t.TempDir(), deployment, "transfer", deployment.Configuration.DiskMB); err == nil {
				t.Fatal("unsafe transfer accepted")
			}
		})
	}
}
