package locale

import (
	"campfire/internal/shared/validation"
	"errors"
)

// PortugueseValidation renders an explicitly marked, Campfire-authored diagnostic.
// Runtime output and unrecognized provider/parser messages have no catalog lookup.
func PortugueseValidation(err error) string {
	for err != nil {
		m := &validation.Message{}
		if errors.As(err, &m) {
			return m.Translate(portugueseValidation, PortugueseValidation)
		}

		cause := errors.Unwrap(err)
		if cause == nil || cause.Error() != err.Error() {
			break
		}

		err = cause
	}

	return ""
}
