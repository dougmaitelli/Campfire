// Package secretstore stores encrypted credentials in the panel state directory.
package secretstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrUnavailable deliberately omits paths, keys, and credential contents.
var ErrUnavailable = errors.New("credentials are unavailable; check the panel state directory")

// Store stores encrypted credentials separately from database configuration.
// Preserve this directory, including its key, with the panel's other private state.
type Store struct{ Directory string }

// Put creates a new immutable credential reference using AES-256-GCM.
func (s Store) Put(value string) (string, error) {
	return s.PutTracked(value, nil)
}

// PutTracked records the new reference before publishing any credential bytes.
// The caller can then recover interrupted writes without scanning other owners' files.
func (s Store) PutTracked(value string, track func(string) error) (string, error) {
	if len(value) == 0 || len(value) > 4096 || s.Directory == "" {
		return "", ErrUnavailable
	}

	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		return "", ErrUnavailable
	}

	key, err := s.key(true)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrUnavailable
	}

	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return "", ErrUnavailable
	}

	ref := "secret-" + rand.Text()
	if track != nil {
		if err := track(ref); err != nil {
			return "", err
		}
	}

	data := gcm.Seal(nil, nil, []byte(value), []byte(ref))

	file, err := os.OpenFile(filepath.Join(s.Directory, ref), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", ErrUnavailable
	}

	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(file.Name())
		}
	}()

	_, writeErr := file.Write(data)
	syncErr := file.Sync()

	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return "", ErrUnavailable
	}

	directory, err := os.Open(s.Directory)
	if err != nil {
		return "", ErrUnavailable
	}

	syncErr = directory.Sync()

	closeErr = directory.Close()
	if syncErr != nil || closeErr != nil {
		return "", ErrUnavailable
	}

	complete = true

	return ref, nil
}

// Get authenticates both the encrypted contents and their reference.
func (s Store) Get(ref string) (string, error) {
	if !validSecretRef(ref) {
		return "", ErrUnavailable
	}

	key, err := s.key(false)
	if err != nil {
		return "", err
	}

	data, err := s.read(ref, 8192)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrUnavailable
	}

	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return "", ErrUnavailable
	}

	plain, err := gcm.Open(nil, nil, data, []byte(ref))
	if err != nil {
		return "", ErrUnavailable
	}

	return string(plain), nil
}

// Delete removes a retired credential without accepting paths or key-file names.
func (s Store) Delete(ref string) error {
	if !validSecretRef(ref) {
		return ErrUnavailable
	}

	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return ErrUnavailable
	}
	defer func() { _ = root.Close() }()

	if err := root.Remove(ref); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ErrUnavailable
	}

	return nil
}

func (s Store) key(create bool) ([]byte, error) {
	key, err := s.read("key", 32)
	if err == nil {
		if len(key) != 32 {
			return nil, ErrUnavailable
		}

		return key, nil
	}

	if !create {
		return nil, ErrUnavailable
	}

	// Never silently replace a missing or damaged key for existing credentials.
	entries, err := os.ReadDir(s.Directory)
	if err != nil {
		return nil, ErrUnavailable
	}

	for _, entry := range entries {
		if entry.Name() == "key" || strings.HasPrefix(entry.Name(), "secret-") {
			return s.key(false)
		}
	}

	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, ErrUnavailable
	}

	temporary, err := os.CreateTemp(s.Directory, ".key-")
	if err != nil {
		return nil, ErrUnavailable
	}
	defer func() { _ = os.Remove(temporary.Name()) }()

	_, writeErr := temporary.Write(key)
	syncErr := temporary.Sync()

	closeErr := temporary.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return nil, ErrUnavailable
	}

	// Linking publishes a complete key without replacing a concurrent creator's key.
	if err := os.Link(temporary.Name(), filepath.Join(s.Directory, "key")); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return nil, ErrUnavailable
		}

		return s.key(false)
	}

	return key, nil
}

func (s Store) read(name string, maximum int64) ([]byte, error) {
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer func() { _ = root.Close() }()

	file, err := root.Open(name)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, ErrUnavailable
	}

	data, err := io.ReadAll(io.LimitReader(file, maximum+1))
	if err != nil || int64(len(data)) > maximum {
		return nil, ErrUnavailable
	}

	return data, nil
}

func validSecretRef(ref string) bool {
	if !strings.HasPrefix(ref, "secret-") || len(ref) < 16 || len(ref) > 128 {
		return false
	}

	for _, char := range ref {
		valid := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-'
		if !valid {
			return false
		}
	}

	return true
}
