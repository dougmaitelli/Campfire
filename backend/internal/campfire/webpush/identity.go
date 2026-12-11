package webpush

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"campfire/internal/shared/agentidentity"

	push "github.com/ergochat/webpush-go/v2"
)

const keyFile = "vapid.json"

type identity struct {
	Public  string          `json:"public"`
	Private *push.VAPIDKeys `json:"private"`
}

// Publish the entire private directory at once. After first use a missing,
// unreadable or mismatched key is an error, not a reason to invalidate every
// device's existing subscription by quietly generating a different identity.
func loadKeys(stateDir string) (*push.VAPIDKeys, error) {
	if stateDir == "" {
		return nil, ErrUnavailable
	}

	dir := filepath.Join(stateDir, "webpush")

	info, err := os.Lstat(dir)
	if err == nil {
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return nil, ErrUnavailable
		}

		return readKeys(dir)
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, ErrUnavailable
	}

	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, ErrUnavailable
	}

	tmp, err := os.MkdirTemp(stateDir, ".webpush-")
	if err != nil {
		return nil, ErrUnavailable
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	keys, err := push.GenerateVAPIDKeys()
	if err != nil {
		return nil, ErrUnavailable
	}

	data, err := json.Marshal(identity{Public: keys.PublicKeyString(), Private: keys})
	if err != nil || agentidentity.WritePrivate(filepath.Join(tmp, keyFile), data) != nil {
		return nil, ErrUnavailable
	}

	if err := os.Rename(tmp, dir); err != nil {
		// Another panel process may have published its complete identity first.
		return readKeys(dir)
	}

	parent, err := os.Open(stateDir)
	if err != nil {
		return nil, ErrUnavailable
	}

	defer func() { _ = parent.Close() }()

	if err := parent.Sync(); err != nil {
		return nil, ErrUnavailable
	}

	return keys, nil
}

func readKeys(dir string) (*push.VAPIDKeys, error) {
	path := filepath.Join(dir, keyFile)

	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return nil, ErrUnavailable
	}

	data, err := os.ReadFile(path)

	var saved identity
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Private == nil || saved.Public != saved.Private.PublicKeyString() {
		return nil, ErrUnavailable
	}

	return saved.Private, nil
}
