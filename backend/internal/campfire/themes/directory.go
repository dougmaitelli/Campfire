package themes

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const maxManifestBytes = 16 << 10
const maxDirectoryEntries = 512

// LoadDirectory loads immediate regular JSON files only. Absent directories are normal;
// malformed entries are isolated and reported rather than failing panel startup.
func LoadDirectory(dir string) Catalog {
	var c Catalog

	folder, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("Cannot read theme directory", "error", err)
		}

		return c
	}

	defer func() { _ = folder.Close() }()
	// Reject oversized directories rather than publishing a filesystem-dependent subset.
	entries, err := folder.ReadDir(maxDirectoryEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		slog.Warn("Cannot enumerate theme directory", "error", err)
		return c
	}

	if len(entries) > maxDirectoryEntries {
		slog.Warn("Skipping oversized theme directory", "directory", dir, "limit", maxDirectoryEntries)
		return c
	}

	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })

	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		if len(c.entries) >= maxEntries {
			slog.Warn("Theme catalog limit reached", "limit", maxEntries)
			break
		}

		if err := loadFile(&c, dir, entry); err != nil {
			slog.Warn("Skipping theme file", "file", entry.Name(), "error", err)
		}
	}

	return c
}
func loadFile(c *Catalog, dir string, entry fs.DirEntry) error {
	f, err := os.OpenFile(filepath.Join(dir, entry.Name()), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() || info.Size() > maxManifestBytes {
		return errors.New("expected a regular file of at most 16 KiB")
	}

	data, err := io.ReadAll(io.LimitReader(f, maxManifestBytes+1))
	if err != nil {
		return err
	}

	if len(data) > maxManifestBytes {
		return errors.New("theme exceeds 16 KiB")
	}

	var m Manifest
	if err := decodeManifest(data, &m); err != nil {
		return err
	}

	return c.Register(entry.Name(), m)
}

func decodeManifest(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid manifest: %w", err)
	}

	if dec.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after manifest")
	}

	return nil
}
