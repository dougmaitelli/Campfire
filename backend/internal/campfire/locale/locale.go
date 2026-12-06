// Package locale resolves user-facing language at the point of presentation.
package locale

import (
	"strings"

	"golang.org/x/text/language"
)

// Supported reports whether a catalog exists for this exact account preference.
func Supported(tag string) bool { _, ok := bundled.catalogs[tag]; return ok }

// match prefers the exact regional catalog, then a less specific catalog.
// When only regional translations ship, use CLDR's likely region for the base
// language rather than choosing whichever file was loaded first.
func (r *Registry) match(tag language.Tag) (Translator, bool) {
	base, script, region := tag.Raw()
	if base.String() == "und" {
		return Translator{}, false
	}

	stem := base.String()
	if script.String() != "Zzzz" {
		stem += "-" + script.String()
	}

	for key := tag.String(); key != ""; {
		if c, ok := r.catalogs[key]; ok {
			return Translator{key, c}, true
		}

		// A regional catalog without an explicit script is eligible only if
		// its inferred script agrees with the one the caller requested.
		if key == stem && script.String() != "Zzzz" {
			regionTag := region
			if regionTag.String() == "ZZ" {
				regionTag, _ = language.Make(stem).Region()
			}

			candidate := base.String() + "-" + regionTag.String()

			inferred, _ := language.Make(candidate).Script()
			if c, ok := r.catalogs[candidate]; ok && inferred == script {
				return Translator{candidate, c}, true
			}
		}

		i := strings.LastIndexByte(key, '-')
		if i < 0 {
			break
		}

		key = key[:i]
	}

	region, confidence := language.Make(stem).Region()
	if confidence != language.No {
		key := stem + "-" + region.String()
		if c, ok := r.catalogs[key]; ok {
			return Translator{key, c}, true
		}
	}

	return Translator{}, false
}

// Preference returns a canonical selectable tag, accepting legacy language-only preferences.
func Preference(raw string) (string, bool) {
	tag, err := language.Parse(raw)
	if err != nil {
		return "", false
	}

	if Supported(tag.String()) {
		return tag.String(), true
	}

	base, _, _ := tag.Raw()
	if tag.String() == base.String() {
		if tr, ok := bundled.match(tag); ok {
			return tr.tag, true
		}
	}

	return "", false
}

// Negotiate tries request languages by weight, then the account preference, then English.
func (r *Registry) Negotiate(header, account string) Translator {
	tags, _, _ := language.ParseAcceptLanguage(header)
	if tag, err := language.Parse(account); err == nil {
		tags = append(tags, tag)
	}

	for _, tag := range tags {
		if tr, ok := r.match(tag); ok {
			return tr
		}
	}

	return Translator{English, r.catalogs[English]}
}

// Negotiate selects a bundled translator for a request and account preference.
func Negotiate(header, account string) Translator { return bundled.Negotiate(header, account) }

// Resolve chooses the language tag for a request using the embedded catalogs.
func Resolve(header, account string) string { return bundled.Negotiate(header, account).Language() }
