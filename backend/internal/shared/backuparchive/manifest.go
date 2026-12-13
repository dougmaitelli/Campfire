// Package backuparchive defines the portable backup archive contract.
package backuparchive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"campfire/internal/shared/gamepath"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// Archive limits bound metadata allocation and expanded upload validation.
const (
	Format              = 2
	MetadataLimit       = 2 << 20
	EntryLimit          = 100000
	ExpandedLimit int64 = 100 << 30
)

// Manifest records both restore selection and the inputs needed for recreation.
type Manifest struct {
	Format int `json:"format"`
	model.BackupOptions
	Missing []string `json:"missing,omitempty"`
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	return r.Reader.Read(data)
}

// Validate checks the captured selection and portable authoring inputs.
func (m Manifest) Validate() error {
	if (m.Format != 1 && m.Format != Format) || m.Mode == "" {
		return validation.New("backup.archive.unsupported_format")
	}

	if err := m.BackupOptions.Validate(); err != nil {
		return err
	}

	if m.Format == Format {
		if m.Definition == nil {
			return validation.New("backup.archive.missing_definition")
		}

		definition := m.Definition
		if err := definition.Ember.Validate(); err != nil {
			return validation.New("backup.archive.invalid_ember")
		}

		if definition.Configuration.SparkID != "" || len(definition.Configuration.Ports) != 0 {
			return validation.New("backup.archive.destination_placement")
		}

		if _, err := model.NewDeployment("backup", definition.Configuration, definition.Ember); err != nil {
			return validation.New("backup.archive.invalid_config")
		}
	}

	seen := make(map[string]bool)

	for _, name := range m.Missing {
		optional := false
		for _, item := range m.Paths {
			optional = optional || item.Path == name && !item.Required
		}

		if !optional || seen[name] {
			return validation.New("backup.archive.invalid_missing_path")
		}

		seen[name] = true
	}

	return nil
}

// Tree indexes explicit game-data headers only; implied directories do not
// consume entries or require separate allocations.
type Tree map[string]byte

// Add checks a header against the archive namespace and its capture selection.
func (t Tree) Add(m Manifest, raw string, kind byte) (string, error) {
	name := raw
	if kind == tar.TypeDir {
		name = strings.TrimSuffix(raw, "/")
	}

	if len(t) >= EntryLimit || (kind != tar.TypeReg && kind != tar.TypeDir) || !gamepath.Valid(name, false) ||
		name == model.BackupMetadataName || strings.HasPrefix(name, model.BackupMetadataName+"/") || t[name] != 0 || !m.Includes(name) {
		return "", validation.New("backup.archive.invalid_entry")
	}

	for _, missing := range m.Missing {
		if name == missing || strings.HasPrefix(name, missing+"/") {
			return "", validation.New("backup.archive.missing_entry")
		}
	}

	t[name] = kind

	return name, nil
}

// Validate checks the completed tree, independent of header order. On error
// it identifies the offending path for callers that provide repair guidance.
func (t Tree) Validate(m Manifest) (string, error) {
	for name := range t {
		for parent := name; ; {
			i := strings.LastIndexByte(parent, '/')
			if i < 0 {
				break
			}

			parent = parent[:i]
			if t[parent] == tar.TypeReg {
				return name, validation.New("backup.archive.invalid_entry")
			}
		}
	}

	// Format 1 requires explicit headers; portable roots may be implied.
	for _, item := range m.Paths {
		found := t[item.Path] != 0
		if !found && m.Format == Format {
			prefix := item.Path + "/"
			for name := range t {
				if strings.HasPrefix(name, prefix) {
					found = true
					break
				}
			}
		}

		if found == slices.Contains(m.Missing, item.Path) {
			return item.Path, validation.New("backup.archive.missing_save_root")
		}
	}

	return "", nil
}

// Read reads only the first entry. Legacy archives remain restorable, but are
// not accepted by Inspect for the portable import workflow.
func Read(input io.Reader) (Manifest, error) {
	manifest := Manifest{Format: 1, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull}}

	compressed, err := gzip.NewReader(input)
	if err != nil {
		return manifest, err
	}

	defer func() { _ = compressed.Close() }()

	archive := tar.NewReader(compressed)

	header, err := archive.Next()
	if errors.Is(err, io.EOF) {
		return manifest, nil
	}

	if err != nil {
		return manifest, err
	}

	if header.Name != model.BackupMetadataName {
		return manifest, nil
	}

	return Decode(archive, header)
}

// Decode bounds metadata before allocating or decoding authoring inputs.
func Decode(input io.Reader, header *tar.Header) (Manifest, error) {
	var manifest Manifest
	if header.Typeflag != tar.TypeReg || header.Size < 1 || header.Size > MetadataLimit {
		return manifest, validation.New("backup.archive.invalid_metadata")
	}

	data, err := io.ReadAll(io.LimitReader(input, header.Size))
	if err != nil {
		return manifest, err
	}

	if err := json.Unmarshal(data, &manifest); err != nil {
		return manifest, validation.New("backup.archive.invalid_metadata")
	}

	manifest.Missing = manifest.UpgradeMissingSavedataPaths(manifest.Missing)

	if manifest.Format == Format && manifest.Definition != nil {
		manifest.Definition.Ember.UpgradeStoredSavedataPaths()
	}

	return manifest, manifest.Validate()
}

// Inspect validates the entire upload without extracting files. Errors never
// echo metadata, since authoring inputs can contain credentials.
func Inspect(ctx context.Context, input io.Reader) (Manifest, error) {
	return inspectLimited(ctx, input, ExpandedLimit)
}

func inspectLimited(ctx context.Context, input io.Reader, maxExpanded int64) (Manifest, error) {
	var manifest Manifest

	compressed, err := gzip.NewReader(contextReader{ctx: ctx, Reader: input})
	if err != nil {
		return manifest, validation.New("backup.archive.file_required")
	}

	defer func() { _ = compressed.Close() }()

	archive := tar.NewReader(compressed)

	header, err := archive.Next()
	if err != nil || header.Name != model.BackupMetadataName {
		return manifest, validation.New("backup.archive.missing_metadata")
	}

	manifest, err = Decode(archive, header)
	if err != nil {
		return manifest, err
	}

	if manifest.Format != Format {
		return manifest, validation.New("backup.archive.legacy_format")
	}

	tree := make(Tree)

	var total int64

	for {
		if err := ctx.Err(); err != nil {
			return manifest, err
		}

		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return manifest, validation.New("backup.archive.invalid_archive")
		}

		if header.Size < 0 || header.Size > maxExpanded-total {
			return manifest, validation.New("backup.archive.invalid_entry")
		}

		if _, err := tree.Add(manifest, header.Name, header.Typeflag); err != nil {
			return manifest, err
		}

		total += header.Size
		if _, err := io.CopyN(io.Discard, archive, header.Size); err != nil {
			return manifest, validation.New("backup.archive.incomplete")
		}
	}

	if _, err := tree.Validate(manifest); err != nil {
		return manifest, err
	}

	if n, err := io.Copy(io.Discard, io.LimitReader(compressed, model.FileLimit)); err != nil || n == model.FileLimit {
		return manifest, validation.New("backup.archive.checksum")
	}

	return manifest, nil
}
