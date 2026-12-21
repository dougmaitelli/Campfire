package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"path"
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
	if validateModule == nil {
		return Package{}, ErrInvalid
	}

	files, manifest, err := packageFiles(data)
	if err != nil {
		return Package{}, err
	}

	p := Package{Manifest: manifest}

	for name, f := range files {
		if name == "manifest.json" {
			continue
		}

		content, err := readMember(f)
		if err != nil {
			return Package{}, err
		}

		switch name {
		case "plugin.wasm":
			p.Module = content
		case "icon.png":
			config, err := png.DecodeConfig(bytes.NewReader(content))
			if err != nil || config.Width > 1024 || config.Height > 1024 {
				return Package{}, ErrInvalid
			}
		case "LICENSE":
			if !utf8.Valid(content) {
				return Package{}, ErrInvalid
			}
		default:
			if !validPageFile(name, content, files) {
				return Package{}, ErrInvalid
			}
		}
	}

	if validateModule(ctx, p.Module, p.Manifest) != nil {
		return Package{}, ErrInvalid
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
		return nil, Manifest{}, ErrInvalid
	}

	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) < 2 || len(z.File) > 4+maxPageFiles {
		return nil, Manifest{}, ErrInvalid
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
				return nil, Manifest{}, ErrInvalid
			}

			uiRemaining -= f.UncompressedSize64
			limit = maxAssetBytes

			if path.Ext(f.Name) == ".html" {
				limit = maxHTMLBytes
			}
		}

		if files[f.Name] != nil || !f.Mode().IsRegular() || f.Flags&1 != 0 || f.UncompressedSize64 == 0 || f.UncompressedSize64 > min(remaining, limit) {
			return nil, Manifest{}, ErrInvalid
		}

		remaining -= f.UncompressedSize64
		files[f.Name] = f
	}

	if files["manifest.json"] == nil || files["plugin.wasm"] == nil {
		return nil, Manifest{}, ErrInvalid
	}

	var manifest Manifest

	raw, err := readMember(files["manifest.json"])
	if err != nil || !decodeManifest(raw, &manifest) || (uiCount != 0) != (len(manifest.Pages) != 0) {
		return nil, Manifest{}, ErrInvalid
	}

	for _, page := range manifest.Pages {
		if files[page.Entry] == nil {
			return nil, Manifest{}, ErrInvalid
		}
	}

	for name := range files {
		if path.Ext(name) == ".html" && !manifest.hasPageEntry(name) {
			return nil, Manifest{}, ErrInvalid
		}

		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if files[dir] != nil {
				return nil, Manifest{}, ErrInvalid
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

func decodeManifest(data []byte, m *Manifest) bool {
	if !utf8.Valid(data) || !json.Valid(data) || !uniqueFields(json.NewDecoder(bytes.NewReader(data)), 0) {
		return false
	}

	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()

	if d.Decode(m) != nil || !m.Valid() {
		return false
	}

	// An action may need no capabilities. Keep the approval list an array.
	if m.Permissions == nil {
		m.Permissions = []string{}
	}

	return true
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
