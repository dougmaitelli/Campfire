//go:build !production

package devspark

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"campfire/internal/shared/model"
	sparkruntime "campfire/internal/spark/runtime"
)

// The former simulator downloaded the encoded strings but restored the logical
// files. Keep just the affected member sizes, not a second copy of game data.
// Provenance belongs to the immutable bytes, not their mutable placement: a
// frozen move or a backup copy can outlive the original volume and filename.
const legacyArchiveIndex = ".legacy-backup-members"

type legacyMembers map[string]int64

func indexLegacyBackup(stage string, archive []byte, files map[string]string) error {
	var members legacyMembers

	for name, content := range files {
		encoded, ok := strings.CutPrefix(content, encodedFilePrefix)
		if !ok || name == model.BackupMetadataName || strings.HasSuffix(name, "/") {
			continue
		}
		// Match legacyFileContent's DecodeString, including leaving invalid
		// markers literal. A streaming decoder alone may accept an interior
		// padding character if it lands exactly at a read boundary.
		if strings.Contains(strings.TrimRight(encoded, "=\r\n"), "=") {
			continue
		}

		size, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
		if err != nil {
			continue
		}

		if members == nil {
			members = make(legacyMembers)
		}

		members[name] = size
	}

	if len(members) == 0 {
		return nil
	}

	dir := filepath.Join(stage, legacyArchiveIndex, strconv.Itoa(len(archive)))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	data, err := json.Marshal(members)
	if err != nil {
		return err
	}

	sum := sha256.Sum256(archive)

	return os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])), data, 0600)
}

func (r *Runtime) legacyRestoreDecoder(archive io.Reader, size int64) (sparkruntime.RestoreMember, error) {
	// Ordinary archives don't need a second read. Only hash a candidate if
	// this world imported an affected archive of exactly its compressed size.
	dir, err := os.OpenRoot(filepath.Join(r.root, "nodes", legacyArchiveIndex, strconv.FormatInt(size, 10)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	defer func() { _ = dir.Close() }()

	hash := sha256.New()
	if _, err := io.Copy(hash, archive); err != nil {
		return nil, err
	}

	data, err := dir.ReadFile(hex.EncodeToString(hash.Sum(nil)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var members legacyMembers
	if err := json.Unmarshal(data, &members); err != nil {
		return nil, err
	}

	return members.decode, nil
}

func (members legacyMembers) decode(name string, content io.Reader, size int64) (io.Reader, int64, error) {
	decoded, ok := members[name]
	if !ok {
		return content, size, nil
	}

	var marker [len(encodedFilePrefix)]byte
	if _, err := io.ReadFull(content, marker[:]); err != nil {
		return nil, 0, err
	}

	if string(marker[:]) != encodedFilePrefix {
		return nil, 0, errors.New("legacy backup contents do not match their recorded member")
	}

	return base64.NewDecoder(base64.StdEncoding, content), decoded, nil
}
