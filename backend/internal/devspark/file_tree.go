//go:build !production

package devspark

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"strings"
	"unicode/utf8"
)

// fileTree holds raw contents in memory. Its JSON representation remains readable
// by the legacy archive decoder and is lossless for both SQLite and transfers.
// null is a missing volume; {} is an installed (or staged), empty volume.
type fileTree map[string]string

const encodedFilePrefix = "\x00archive:"

func (files fileTree) MarshalJSON() ([]byte, error) {
	var encoded map[string]string

	for name, contents := range files {
		if utf8.ValidString(contents) && !strings.HasPrefix(contents, encodedFilePrefix) {
			continue
		}

		if encoded == nil {
			encoded = maps.Clone(files)
		}

		encoded[name] = encodedFilePrefix + base64.StdEncoding.EncodeToString([]byte(contents))
	}

	if encoded == nil {
		encoded = files
	}

	return json.Marshal(encoded)
}

func legacyFileContent(contents string) string {
	if encoded, ok := strings.CutPrefix(contents, encodedFilePrefix); ok {
		if data, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			return string(data)
		}
	}

	return contents
}

func (files *fileTree) UnmarshalJSON(data []byte) error {
	var values map[string]string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}

	for name, contents := range values {
		values[name] = legacyFileContent(contents)
	}

	*files = values

	return nil
}
