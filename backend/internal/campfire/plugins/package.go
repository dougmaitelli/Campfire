package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// Package holds the executable bytes and identity reviewed by the administrator.
type Package struct {
	Manifest Manifest
	Digest   string
	Module   []byte
	archive  []byte // Original, digest-bound ZIP, retained only for page plugins.
}

// Parse checks archive contents and requires the host to validate the module
// against its manifest. No package member is extracted to disk. The caller
// must not modify data before publishing the returned package.
func Parse(ctx context.Context, data []byte, validateModule func(context.Context, []byte, Manifest) error) (Package, error) {
	p, err := parse(ctx, data, validateModule)
	if err != nil {
		return Package{}, ErrInvalid
	}

	return p, nil
}

// Check runs admission with diagnostics for offline authors only. Callers serving
// requests must use Parse, which discards these details.
func Check(ctx context.Context, data []byte, validateModule func(context.Context, []byte, Manifest) error) error {
	_, err := parse(ctx, data, validateModule)

	return err
}

func parse(ctx context.Context, data []byte, validateModule func(context.Context, []byte, Manifest) error) (Package, error) {
	if validateModule == nil {
		return Package{}, errors.New("plugin.wasm: supply a module validator")
	}

	files, manifest, err := packageFiles(data)
	if err != nil {
		return Package{}, err
	}

	p := Package{Manifest: manifest}

	// Keep the first diagnostic stable even when several members are invalid.
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if name == "manifest.json" {
			continue
		}

		content, err := readMember(files[name])
		if err != nil {
			return Package{}, errors.New("archive: rebuild the ZIP with readable, intact members")
		}

		switch name {
		case "plugin.wasm":
			p.Module = content
		case "icon.png":
			config, err := png.DecodeConfig(bytes.NewReader(content))
			if err != nil || config.Width > 1024 || config.Height > 1024 {
				return Package{}, errors.New("icon.png: use a PNG no larger than 1024 by 1024 pixels")
			}
		case "LICENSE":
			if !utf8.Valid(content) {
				return Package{}, errors.New("LICENSE: use UTF-8 text")
			}
		default:
			if !validPageFile(name, content, files) {
				return Package{}, errors.New("ui: check page markup, local references, text encoding and size limits")
			}
		}
	}

	if validateModule(ctx, p.Module, p.Manifest) != nil {
		return Package{}, errors.New("plugin.wasm: check the WebAssembly ABI, import permissions and resource limits")
	}

	p.Digest = moduleHash(data)

	if len(manifest.Pages) > 0 {
		p.archive = data
	}

	return p, nil
}

// Index bounded, unambiguous members before decompressing any of them. Page
// reads use the same checks without inflating the module or unrelated assets.
func packageFiles(data []byte) (map[string]*zip.File, Manifest, error) {
	if len(data) > MaxPackageBytes {
		return nil, Manifest{}, errors.New("archive: limit the ZIP to 16 MiB")
	}

	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, Manifest{}, errors.New("archive: provide a valid ZIP file")
	}

	if len(z.File) < 2 {
		return nil, Manifest{}, errors.New("archive: include manifest.json and plugin.wasm")
	}

	if len(z.File) > 4+maxPageFiles {
		return nil, Manifest{}, errors.New("archive: reduce the number of files")
	}

	limits := map[string]uint64{"manifest.json": 64 << 10, "plugin.wasm": MaxPackageBytes, "icon.png": 1 << 20, "LICENSE": 128 << 10}
	files := make(map[string]*zip.File, len(z.File))
	remaining := uint64(MaxPackageBytes)
	uiRemaining := uint64(maxPageBytes)
	uiCount := 0

	for _, f := range z.File {
		limit := limits[f.Name]
		if strings.HasPrefix(f.Name, "ui/") {
			uiCount++

			if uiCount > maxPageFiles || !validPagePath(f.Name) || f.UncompressedSize64 > uiRemaining {
				return nil, Manifest{}, errors.New("ui: check page paths, file count and expanded size")
			}

			uiRemaining -= f.UncompressedSize64
			limit = maxAssetBytes

			if path.Ext(f.Name) == ".html" {
				limit = maxHTMLBytes
			}
		}

		switch {
		case files[f.Name] != nil:
			return nil, Manifest{}, errors.New("archive: remove duplicate files")
		case !f.Mode().IsRegular() || f.Flags&1 != 0 || f.UncompressedSize64 == 0:
			return nil, Manifest{}, errors.New("archive: include only nonempty, unencrypted regular files")
		case f.UncompressedSize64 > min(remaining, limit):
			if limit == 0 {
				return nil, Manifest{}, errors.New("archive: remove unrecognized files")
			}

			return nil, Manifest{}, errors.New("archive: reduce expanded files to meet individual and total size limits")
		}

		remaining -= f.UncompressedSize64
		files[f.Name] = f
	}

	if files["manifest.json"] == nil || files["plugin.wasm"] == nil {
		return nil, Manifest{}, errors.New("archive: include manifest.json and plugin.wasm")
	}

	var manifest Manifest

	raw, err := readMember(files["manifest.json"])
	if err != nil {
		return nil, Manifest{}, errors.New("manifest.json: rebuild the ZIP with a readable manifest")
	}

	if err := decodeManifest(raw, &manifest); err != nil {
		return nil, Manifest{}, err
	}

	if (uiCount != 0) != (len(manifest.Pages) != 0) {
		return nil, Manifest{}, errors.New("manifest.json.pages: include ui files exactly when pages are declared")
	}

	for i, page := range manifest.Pages {
		if files[page.Entry] == nil {
			return nil, Manifest{}, fmt.Errorf("manifest.json.pages[%d].entry: include the declared HTML file in the archive", i)
		}
	}

	for _, f := range z.File {
		name := f.Name
		if path.Ext(name) == ".html" && !manifest.hasPageEntry(name) {
			return nil, Manifest{}, errors.New("manifest.json.pages: declare every bundled HTML file")
		}

		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if files[dir] != nil {
				return nil, Manifest{}, errors.New("archive: do not use a file as a directory")
			}
		}
	}

	return files, manifest, nil
}

func readMember(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, ErrInvalid
	}

	content := make([]byte, f.UncompressedSize64)
	_, err = io.ReadFull(r, content)

	var extra [1]byte

	n, end := r.Read(extra[:])
	if r.Close() != nil || err != nil || n != 0 || end != io.EOF {
		return nil, ErrInvalid
	}

	return content, nil
}

func decodeManifest(data []byte, m *Manifest) error {
	if !utf8.Valid(data) || !json.Valid(data) {
		return errors.New("manifest.json: use valid UTF-8 JSON")
	}

	if !uniqueFields(json.NewDecoder(bytes.NewReader(data)), 0) {
		return errors.New("manifest.json: use unique lowercase keys, no nulls and at most 12 levels of nesting")
	}

	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()

	if d.Decode(m) != nil {
		return errors.New("manifest.json: remove unknown fields and check value types")
	}

	if err := m.validate(); err != nil {
		return err
	}

	// An action may need no capabilities. Keep the approval list an array.
	if m.Permissions == nil {
		m.Permissions = []string{}
	}

	return nil
}

// encoding/json otherwise silently merges duplicate fields and accepts case
// aliases. Manifest keys, including subscription field names, are lowercase.
func uniqueFields(d *json.Decoder, depth int) bool {
	token, err := d.Token()
	if err != nil || depth > 12 || token == nil {
		return false
	}

	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)

		for d.More() {
			key, err := d.Token()

			name, ok := key.(string)
			if err != nil || !ok || !manifestKey.MatchString(name) || seen[name] || !uniqueFields(d, depth+1) {
				return false
			}

			seen[name] = true
		}
	case json.Delim('['):
		for d.More() {
			if !uniqueFields(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}

	_, err = d.Token()

	return err == nil
}
