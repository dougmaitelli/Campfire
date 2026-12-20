package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"io"
	"unicode/utf8"
)

// Package holds the executable bytes and identity reviewed by the administrator.
type Package struct {
	Manifest Manifest
	Digest   string
	Module   []byte
}

// Parse checks archive contents and requires the host to validate the module
// against its manifest. No package member is extracted to disk.
func Parse(ctx context.Context, data []byte, validateModule func(context.Context, []byte, Manifest) error) (Package, error) {
	if validateModule == nil || len(data) > MaxPackageBytes {
		return Package{}, ErrInvalid
	}

	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) < 2 || len(z.File) > 4 {
		return Package{}, ErrInvalid
	}

	limits := map[string]uint64{"manifest.json": 64 << 10, "plugin.wasm": MaxPackageBytes, "icon.png": 1 << 20, "LICENSE": 128 << 10}
	remaining := uint64(MaxPackageBytes)

	var p Package

	for _, f := range z.File {
		if !f.Mode().IsRegular() || f.Flags&1 != 0 || f.UncompressedSize64 == 0 || f.UncompressedSize64 > min(remaining, limits[f.Name]) {
			return Package{}, ErrInvalid
		}

		delete(limits, f.Name)
		remaining -= f.UncompressedSize64

		r, err := f.Open()
		if err != nil {
			return Package{}, ErrInvalid
		}

		content := make([]byte, f.UncompressedSize64)
		_, err = io.ReadFull(r, content)

		var extra [1]byte

		n, end := r.Read(extra[:])
		if r.Close() != nil || err != nil || n != 0 || end != io.EOF {
			return Package{}, ErrInvalid
		}

		switch f.Name {
		case "manifest.json":
			if !decodeManifest(content, &p.Manifest) {
				return Package{}, ErrInvalid
			}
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
		}
	}

	if p.Manifest.ID == "" || p.Module == nil || validateModule(ctx, p.Module, p.Manifest) != nil {
		return Package{}, ErrInvalid
	}

	digest := sha256.Sum256(data)
	p.Digest = hex.EncodeToString(digest[:])

	return p, nil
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
