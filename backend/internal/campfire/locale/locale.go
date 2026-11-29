// Package locale resolves user-facing language at the point of presentation.
package locale

import (
	"golang.org/x/text/language"
)

// Supported reports whether a tag is a selectable account language.
func Supported(tag string) bool { return tag == "en" || tag == "pt" }

// Resolve chooses the highest-weight supported request language, then the account preference, then English.
func Resolve(header, account string) string {
	tags, _, err := language.ParseAcceptLanguage(header)
	if err == nil {
		for _, tag := range tags {
			base, _, _ := tag.Raw()

			code := base.String()
			if Supported(code) {
				return code
			}
		}
	}

	if Supported(account) {
		return account
	}

	return "en"
}
