//go:build !production

package devspark

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

type backupRecord struct {
	Missing   []string            `gorm:"serializer:json;type:text"`
	Options   model.BackupOptions `gorm:"serializer:json;type:text"`
	ServerID  string              `gorm:"primaryKey"`
	Name      string              `gorm:"primaryKey"`
	Files     map[string]string   `gorm:"serializer:json"` // the historical tar encoder archived binary markers verbatim
	CreatedAt time.Time
	Archive   []byte // exact bytes created or imported; never re-encode on download
	Size      int64  `gorm:"not null;default:0"`
}

func (backupRecord) TableName() string { return "mock_backups" }

func archiveBackup(serverID, name string, data []byte, manifest backuparchive.Manifest, at time.Time) backupRecord {
	return backupRecord{ServerID: serverID, Name: name, Archive: data, Size: int64(len(data)), Options: manifest.BackupOptions, Missing: manifest.Missing, CreatedAt: at}
}

// backupArchive reproduces the historical tar layout for map-backed backups.
func backupArchive(record backupRecord) ([]byte, error) {
	if record.Archive != nil {
		if err := validateLegacyBackupFiles(record.ServerID, record.Name, record.Files); err != nil {
			return nil, err
		}

		if err := validateArchivedBackup(record); err != nil {
			return nil, fmt.Errorf("backup %s/%s: %w", record.ServerID, record.Name, err)
		}

		return record.Archive, nil
	}

	files := record.Files
	if record.Options.Mode != "" {
		files = maps.Clone(files)
	}

	data, err := encodeSnapshot(files, record.Options, record.Missing, record.CreatedAt, nil)
	if err != nil {
		return nil, fmt.Errorf("backup %s/%s: %w", record.ServerID, record.Name, err)
	}

	return data, nil
}

// The old restore assigned the map directly; Spark extracts it into a real
// game tree. Neither a private staging path nor a file used as a directory
// can be imported losslessly, even when the live tree no longer contains it.
func validateLegacyBackupFiles(server, backup string, files map[string]string) error {
	if err := validateBackupMap(backuparchive.Manifest{}, files); err != nil {
		return fmt.Errorf("backup %s/%s: %w", server, backup, err)
	}

	return nil
}

// An immutable receipt can be the only surviving backup. Validate its own
// member names rather than assuming that an optional unpacked row is complete.
func validateArchivedBackup(record backupRecord) error {
	z, err := gzip.NewReader(bytes.NewReader(record.Archive))
	if err != nil {
		return err
	}
	defer func() { _ = z.Close() }()

	r := tar.NewReader(z)
	tree := make(backuparchive.Tree)

	var manifest backuparchive.Manifest

	var expanded int64

	for i := 0; ; i++ {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return err
		}

		key := h.Name
		if i == 0 && key == model.BackupMetadataName {
			manifest, err = decodeBackupManifest(r, h)
			if err != nil {
				return err
			}

			continue
		}

		if _, err := tree.Add(manifest, key, h.Typeflag); err != nil {
			return fmt.Errorf("invalid backup member %q: %w", key, err)
		}

		if h.Size < 0 || h.Size > backuparchive.ExpandedLimit-expanded {
			return fmt.Errorf("excessive member %q", key)
		}

		expanded += h.Size
	}

	if n, err := io.Copy(io.Discard, io.LimitReader(z, 1<<20)); err != nil || n == 1<<20 {
		return errors.New("backup checksum or trailing data is invalid")
	}

	return validateBackupTree(manifest, tree)
}

// Use the restore decoder, including its compatibility rules for old full
// snapshots. Never upgrade the bytes or print private authoring inputs.
func decodeBackupManifest(r io.Reader, h *tar.Header) (backuparchive.Manifest, error) {
	m, err := backuparchive.Decode(r, h)
	if err != nil {
		return m, fmt.Errorf("invalid member %q (capture paths %v, missing %q): %w", h.Name, m.Paths, m.Missing, err)
	}

	return m, nil
}

func validateBackupMap(m backuparchive.Manifest, files map[string]string) error {
	tree := make(backuparchive.Tree, min(len(files), backuparchive.EntryLimit))
	for key, content := range files {
		kind := byte(tar.TypeReg)
		if strings.HasSuffix(key, "/") {
			kind = tar.TypeDir

			if content != "" {
				return fmt.Errorf("file contents at directory %q", key)
			}
		}

		if _, err := tree.Add(m, key, kind); err != nil {
			return fmt.Errorf("cannot restore game path %q: %w", key, err)
		}
	}

	return validateBackupTree(m, tree)
}

func validateBackupTree(m backuparchive.Manifest, tree backuparchive.Tree) error {
	if name, err := tree.Validate(m); err != nil {
		return fmt.Errorf("cannot restore game path %q (capture roots %v, missing %q): %w", name, m.Paths, m.Missing, err)
	}

	return nil
}

func encodeSnapshot(files map[string]string, options model.BackupOptions, missing []string, at time.Time, mode func(string) uint32) ([]byte, error) {
	if len(files) > backuparchive.EntryLimit {
		return nil, errors.New("backup exceeds the entry limit")
	}

	var expanded int64
	for _, contents := range files {
		expanded += int64(len(contents))
		if expanded > backuparchive.ExpandedLimit {
			return nil, errors.New("backup exceeds the expanded size limit")
		}
	}

	if options.Mode == "" && (options.Definition != nil || len(options.Paths) != 0 || len(missing) != 0) {
		return nil, fmt.Errorf("missing backup mode for capture paths %v, missing %q", options.Paths, missing)
	}

	if options.Mode != "" {
		options.StopServer = false

		manifest := backuparchive.Manifest{Format: 1, BackupOptions: options, Missing: missing}
		if options.Definition != nil {
			manifest.Format = backuparchive.Format
		}

		metadata, err := json.Marshal(manifest)
		if err != nil {
			return nil, err
		}

		decoded, err := decodeBackupManifest(bytes.NewReader(metadata), &tar.Header{Name: model.BackupMetadataName, Typeflag: tar.TypeReg, Size: int64(len(metadata))})
		if err != nil {
			return nil, err
		}

		if err := validateBackupMap(decoded, files); err != nil {
			return nil, err
		}

		if files == nil {
			files = make(map[string]string)
		}

		files[model.BackupMetadataName] = string(metadata)
	} else if err := validateBackupMap(backuparchive.Manifest{}, files); err != nil {
		return nil, err
	}

	return devfixture.ArchiveWithModes(files, at, mode)
}

// snapshot owns files (a private copy); no filtering or metadata changes reach the volume.
func snapshot(serverID, name string, files map[string]string, modes map[string]uint32, options model.BackupOptions, at time.Time) (backupRecord, error) {
	var missing []string

	if options.Mode == model.BackupModeSavedata {
		for _, item := range options.Paths {
			found := false

			for name := range files {
				if name == item.Path || strings.HasPrefix(name, item.Path+"/") {
					found = true
					break
				}
			}

			if !found && item.Required {
				return backupRecord{}, errors.New("required save-data path is missing")
			}

			if !found {
				missing = append(missing, item.Path)
			}
		}

		if len(missing) == len(options.Paths) {
			return backupRecord{}, errors.New("no declared save-data paths exist")
		}

		maps.DeleteFunc(files, func(name, _ string) bool { return !options.Includes(strings.TrimSuffix(name, "/")) })
	}

	var lookup func(string) uint32

	if options.Mode != "" {
		_, file := files[model.BackupMetadataName]

		_, dir := files[model.BackupMetadataName+"/"]
		if file || dir {
			return backupRecord{}, errors.New("game data contains the reserved backup metadata filename")
		}

		lookup = func(key string) uint32 { return fixturePermissions.mode(modes, key) }
	}

	data, err := encodeSnapshot(files, options, missing, at, lookup)
	if err != nil {
		return backupRecord{}, err
	}

	backup := archiveBackup(serverID, name, data, backuparchive.Manifest{BackupOptions: options, Missing: missing}, at)

	return backup, nil
}

// seedBackupArchive stages the archive and adds its corresponding panel catalog entry.
func (inv fixtureInventory) seedBackupArchive(ctx context.Context, tx *gorm.DB, record *runtimeRecord, entry model.FileEntry, options model.BackupOptions) error {
	tx = tx.WithContext(ctx)

	seedName := strings.TrimPrefix(entry.Name, string(options.Mode)+"-")
	files := devfixture.BackupFiles(record.Files, record.ServerID, seedName)

	backup, err := snapshot(record.ServerID, entry.Name, files, record.FileModes, options, entry.ModifiedAt)
	if err != nil {
		return err
	}

	node, err := nodePath(inv.stage, record.SparkID, record.ServerID)
	if err != nil {
		return err
	}

	if err := writeBackupBytes(inv.stage, filepath.Join(node, "runtime", record.ServerID), backup, backup.Archive); err != nil {
		return err
	}

	return repository.NewBackupRepository(tx).Discover(ctx, database.Backup{ServerID: record.ServerID, Name: entry.Name, Portable: options.Definition != nil, Mode: options.Mode.Normalized(), Size: backup.Size, CreatedAt: entry.ModifiedAt.UnixNano(), Local: true, NoRemote: true, Key: record.ServerID + "/mock/" + entry.Name})
}
