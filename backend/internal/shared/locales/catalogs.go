// Package locales contains the backend's embedded translation catalogs.
package locales

import (
	"embed"
	"encoding/json"
	"sync"
)

// Files contains one JSON catalog per supported language tag.
//
//go:embed *.json
var Files embed.FS

// English validation errors also appear in logs and on Sparks, without a panel
// or a negotiated language. Only decode this section for those consumers.
var englishValidation = sync.OnceValue(func() map[string]string {
	data, err := Files.ReadFile("en.json")
	if err != nil {
		panic(err)
	}

	var c struct {
		Validation map[string]string `json:"validation"`
	}
	if err := json.Unmarshal(data, &c); err != nil {
		panic(err)
	}

	return c.Validation
})

// EnglishValidation looks up the English format string for a stable diagnostic key.
func EnglishValidation(key string) string { return englishValidation()[key] }
