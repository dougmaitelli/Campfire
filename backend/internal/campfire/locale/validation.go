package locale

import (
	"campfire/internal/shared/validation"
	"errors"
)

// Validation renders an explicitly marked, Campfire-authored diagnostic.
// Runtime output and unrecognized provider/parser messages have no catalog lookup.
func (t Translator) Validation(err error) string {
	// Follow a single cause only. Searching an entire joined error would
	// translate its first diagnostic and silently drop the other reasons.
	for ; err != nil; err = errors.Unwrap(err) {
		if m, ok := err.(*validation.Message); ok { //nolint:errorlint // Check this node; errors.As also traverses joined siblings.
			return m.Translate(t.catalog.Validation, t.Validation)
		}
	}

	return ""
}
