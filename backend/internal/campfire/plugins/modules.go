package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"golang.org/x/sys/unix"
)

// ErrModuleUnavailable never includes a path, module contents or a digest.
var ErrModuleUnavailable = fmt.Errorf("%w: plugin module missing or changed", ErrUnavailable)

var packageDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

const (
	moduleFile  = "plugin.wasm"
	archiveFile = "package.zip"
)

// ModuleStore is private panel state, not a directory of auto-loaded plugins.
type ModuleStore struct{ Directory string }

// Lock serializes publication through database commit and garbage collection
// across panel processes. Readers need no lock: open files are immutable.
func (s ModuleStore) Lock() (*os.File, error) {
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		return nil, ErrUnavailable
	}

	dir, err := os.OpenFile(s.Directory, unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrUnavailable
	}

	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = dir.Close()

		return nil, ErrUnavailable
	}

	return dir, nil
}

// Open each component relative to its pinned parent. Neither a symlink nor a
// malformed catalog entry can redirect a read, publication or cleanup.
func moduleDir(parent *os.File, name string, create bool) (*os.File, error) {
	if create {
		if err := unix.Mkdirat(int(parent.Fd()), name, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
	}

	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(fd), filepath.Join(parent.Name(), name)), nil
}

func moduleHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Read verifies the exact buffer passed to the runtime, not a prior path lookup.
func (s ModuleStore) Read(id, digest, expected string) ([]byte, error) {
	return s.readArtifact(id, digest, moduleFile, expected)
}

// VerifyPages checks the private UI archive against the approved package digest.
func (s ModuleStore) VerifyPages(id, digest string) error {
	_, err := s.readArtifact(id, digest, archiveFile, digest)
	return err
}

func (s ModuleStore) readArtifact(id, digest, name, expected string) ([]byte, error) {
	if !pluginID.MatchString(id) || !packageDigest.MatchString(digest) {
		return nil, ErrModuleUnavailable
	}

	root, err := os.OpenFile(s.Directory, unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrModuleUnavailable
	}
	defer func() { _ = root.Close() }()

	plugin, err := moduleDir(root, id, false)
	if err != nil {
		return nil, ErrModuleUnavailable
	}
	defer func() { _ = plugin.Close() }()

	version, err := moduleDir(plugin, digest, false)
	if err != nil {
		return nil, ErrModuleUnavailable
	}
	defer func() { _ = version.Close() }()

	return readArtifact(version, name, expected)
}

func readArtifact(version *os.File, name, expected string) ([]byte, error) {
	fd, err := unix.Openat(int(version.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrModuleUnavailable
	}

	file := os.NewFile(uintptr(fd), name)
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxPackageBytes {
		return nil, ErrModuleUnavailable
	}

	data := make([]byte, info.Size())
	if _, err := io.ReadFull(file, data); err != nil || moduleHash(data) != expected {
		return nil, ErrModuleUnavailable
	}

	return data, nil
}

// Publish returns the module hash and whether all files were newly linked,
// even if a subsequent sync failed. The caller holds Lock through the catalog
// change and any cleanup; a reused file may belong to another catalog.
func (s ModuleStore) Publish(root *os.File, p Package) (string, bool, error) {
	if !pluginID.MatchString(p.Manifest.ID) || !packageDigest.MatchString(p.Digest) || len(p.Module) == 0 || len(p.Module) > MaxPackageBytes {
		return "", false, ErrInvalid
	}

	if (len(p.Manifest.Pages) != 0) != (p.archive != nil) || (p.archive != nil && moduleHash(p.archive) != p.Digest) {
		return "", false, ErrInvalid
	}

	plugin, err := moduleDir(root, p.Manifest.ID, true)
	if err != nil {
		return "", false, ErrUnavailable
	}
	defer func() { _ = plugin.Close() }()

	version, err := moduleDir(plugin, p.Digest, true)
	if err != nil {
		return "", false, ErrUnavailable
	}
	defer func() { _ = version.Close() }()

	hash := moduleHash(p.Module)

	created, err := publishArtifact(root, version, moduleFile, hash, p.Module)
	if err != nil {
		return "", false, err
	}

	if p.archive != nil {
		added, err := publishArtifact(root, version, archiveFile, p.Digest, p.archive)
		if err != nil {
			// Do not let version cleanup remove a pre-existing archive.
			if created {
				_ = unix.Unlinkat(int(version.Fd()), moduleFile, 0)
			}

			return "", false, err
		}

		created = created && added
	}

	state, err := os.Open(filepath.Dir(s.Directory))
	if err != nil {
		return "", created, ErrUnavailable
	}
	defer func() { _ = state.Close() }()

	if version.Sync() != nil || plugin.Sync() != nil || root.Sync() != nil || state.Sync() != nil {
		return "", created, ErrUnavailable
	}

	return hash, created, nil
}

func publishArtifact(root, version *os.File, name, hash string, data []byte) (bool, error) {
	// A crashed writer can leave only this private staging name. The lock
	// ensures no other writer is using it.
	parent := int(root.Fd())
	if err := removePending(parent); err != nil {
		return false, ErrUnavailable
	}

	fd, err := unix.Openat(parent, ".pending", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0400)
	if err != nil {
		return false, ErrUnavailable
	}
	defer func() { _ = removePending(parent) }()

	file := os.NewFile(uintptr(fd), ".pending")
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()

	if writeErr != nil || syncErr != nil || closeErr != nil {
		return false, ErrUnavailable
	}

	err = unix.Linkat(parent, ".pending", int(version.Fd()), name, 0)
	if errors.Is(err, unix.EEXIST) {
		_, err := readArtifact(version, name, hash)
		return false, err
	}

	if err != nil {
		return false, ErrUnavailable
	}

	return true, nil
}

func removePending(fd int) error {
	err := unix.Unlinkat(fd, ".pending", 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}

	return err
}

// RemoveVersion retires a single rejected or superseded package. The caller
// holds Lock through the catalog decision and removal.
func (s ModuleStore) RemoveVersion(root *os.File, id, digest string) error {
	if !pluginID.MatchString(id) || !packageDigest.MatchString(digest) {
		return ErrInvalid
	}

	plugin, err := moduleDir(root, id, false)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}

	if err != nil {
		return err
	}

	defer func() { _ = plugin.Close() }()

	if err := removeVersion(plugin, digest); err != nil {
		return err
	}

	return removeEmptyDir(root, id)
}

// Remove deletes all managed versions of an explicitly uninstalled plugin under Lock.
func (s ModuleStore) Remove(root *os.File, id string) error {
	if !pluginID.MatchString(id) {
		return ErrInvalid
	}

	plugin, err := moduleDir(root, id, false)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}

	if err != nil {
		return err
	}

	defer func() { _ = plugin.Close() }()

	entries, err := plugin.ReadDir(-1)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		digest := entry.Name()
		if entry.IsDir() && packageDigest.MatchString(digest) {
			if err := removeVersion(plugin, digest); err != nil {
				return err
			}
		}
	}

	return removeEmptyDir(root, id)
}

func removeVersion(plugin *os.File, digest string) error {
	version, err := moduleDir(plugin, digest, false)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}

	if err != nil {
		return err
	}

	defer func() { _ = version.Close() }()

	for _, name := range []string{moduleFile, archiveFile} {
		if err := unix.Unlinkat(int(version.Fd()), name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return err
		}
	}

	return removeEmptyDir(plugin, digest)
}

func removeEmptyDir(parent *os.File, name string) error {
	err := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
	if errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.ENOENT) {
		return nil
	}

	return err
}
