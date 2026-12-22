//go:build !production

package devspark

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/campfire/service"

	"gorm.io/gorm"
)

const (
	mockGameFeedURL = "https://releases.example.com/gamefeed.campfire-plugin"
	mockBackupURL   = "https://mock.campfire.invalid/backups.campfire-plugin"
)

// Match the initial upload in e2e/plugins.spec.ts so an update retains settings.
func mockGameFeed() plugins.Manifest {
	return plugins.Manifest{
		Schema: 1, APIVersion: 1, ID: "community.gamefeed", Name: "Game feed", Version: "1.0.0",
		Description: "Process game events for selected servers.", Author: "Community", UpdateURL: mockGameFeedURL,
		Permissions: []string{"events.game", plugins.PermissionHTTP},
		Network:     plugins.Network{Hosts: []string{"events.example.com"}},
		Subscriptions: []serverevents.Subscription{
			{Category: serverevents.GameEvents, Rules: []serverevents.EventRule{{Type: "player.joined"}}},
		},
		Settings: []plugins.Setting{
			{Key: "channel", Label: "Channel", Type: "string", Required: true},
			{Key: "token", Label: "Access token", Type: "secret", Required: true},
			{Key: "limit", Label: "Message limit", Type: "integer"},
			{Key: "details", Label: "Include details", Type: "boolean"},
		},
	}
}

func mockBackupFeed() plugins.Manifest {
	return plugins.Manifest{
		Schema: 1, APIVersion: 1, ID: "mock.backups", Name: "Backup feed · Mock", Version: "1.0.0",
		UpdateURL: mockBackupURL, Permissions: []string{"events.backups"},
	}
}

// FetchPluginUpdate never contacts the publisher, even for user-supplied URLs.
func (*Runtime) FetchPluginUpdate(ctx context.Context, address string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	switch address {
	case mockGameFeedURL:
		candidate := mockGameFeed()
		candidate.Version = "1.1.0"
		candidate.Permissions = append(candidate.Permissions, plugins.PermissionStorage)

		return mockPluginPackage(candidate)
	case mockBackupURL:
		return mockPluginPackage(mockBackupFeed())
	default:
		return nil, errors.New("no mock plugin update is configured for this URL")
	}
}

// The digest covers the entire ZIP. Store entries in fixed order without timestamps.
func mockPluginPackage(manifest plugins.Manifest) ([]byte, error) {
	// (module (memory (export "memory") 1) (func (export "handle") (result i32) i32.const 0))
	const module = "\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x00\x0a\x06\x01\x04\x00\x41\x00\x0b"

	var buf bytes.Buffer

	z := zip.NewWriter(&buf)

	w, err := z.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Store})
	if err != nil {
		return nil, err
	}

	if err := json.NewEncoder(w).Encode(manifest); err != nil {
		return nil, err
	}

	w, err = z.CreateHeader(&zip.FileHeader{Name: "plugin.wasm", Method: zip.Store})
	if err != nil {
		return nil, err
	}

	if _, err := io.WriteString(w, module); err != nil {
		return nil, err
	}

	if err := z.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// Install only in a fresh developer world, leaving every example unapproved
// and opted out. Browser tests upload their own packages to an empty inventory.
func (r *Runtime) seedPluginUpdates(ctx context.Context, tx *gorm.DB) error {
	panel := service.NewPluginService(tx, filepath.Dir(r.root), nil)
	panel.Updates.WithFetcher(r.FetchPluginUpdate)

	for _, manifest := range []plugins.Manifest{
		mockGameFeed(), mockBackupFeed(),
		{
			Schema: 1, APIVersion: 1, ID: "mock.alerts", Name: "Offline alerts · Mock", Version: "1.0.0",
			UpdateURL: "https://mock.campfire.invalid/offline.campfire-plugin", Permissions: []string{"events.alerts"},
		},
	} {
		data, err := mockPluginPackage(manifest)
		if err != nil {
			return err
		}

		view, err := panel.Install(ctx, data)
		if err != nil {
			return err
		}

		if _, err := panel.Updates.Check(ctx, manifest.ID, view.Revision); err != nil {
			return err
		}
	}

	return nil
}
