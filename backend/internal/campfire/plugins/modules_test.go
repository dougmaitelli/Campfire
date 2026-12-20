package plugins_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/plugins"
)

func TestPluginModuleStoreRejectsLinksAndNeverOverwrites(t *testing.T) {
	store := plugins.ModuleStore{Directory: t.TempDir()}
	p := plugins.Package{Manifest: plugins.Manifest{ID: "example.test"}, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("package"))), Module: []byte("approved")}

	dir, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()

	hash, created, err := store.Publish(dir, p)
	if err != nil || !created {
		t.Fatal("new module not reported", err)
	}

	if got, created, err := store.Publish(dir, p); err != nil || created || got != hash {
		t.Fatal("reused module reported as new or changed", err)
	}

	conflict := p
	conflict.Module = []byte("different")

	if _, created, err := store.Publish(dir, conflict); !errors.Is(err, plugins.ErrModuleUnavailable) || created {
		t.Fatal("replaced a published module", err)
	}

	if got, err := store.Read(p.Manifest.ID, p.Digest, hash); err != nil || !bytes.Equal(got, p.Module) {
		t.Fatal("conflicting publication changed the installed bytes", err)
	}

	version := filepath.Join(store.Directory, p.Manifest.ID, p.Digest)
	external := filepath.Join(t.TempDir(), "version")

	if err := os.Rename(version, external); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(external, version); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Read(p.Manifest.ID, p.Digest, hash); !errors.Is(err, plugins.ErrModuleUnavailable) {
		t.Fatal("read through a directory symlink", err)
	}

	if _, created, err := store.Publish(dir, p); !errors.Is(err, plugins.ErrUnavailable) || created {
		t.Fatal("published through a directory symlink", err)
	}

	if err := store.RemoveVersion(dir, p.Manifest.ID, p.Digest); err == nil {
		t.Fatal("removed a version through a directory symlink")
	}

	if err := store.Remove(dir, p.Manifest.ID); err != nil {
		t.Fatal(err)
	}

	if data, err := os.ReadFile(filepath.Join(external, "plugin.wasm")); err != nil || !bytes.Equal(data, p.Module) {
		t.Fatal("cleanup modified an external file", err)
	}
}
