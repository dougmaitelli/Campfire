package model

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ContentSearchBudget reserves candidate bytes before reading a file. The zero
// value starts a new search; a skipped large file leaves room for smaller ones.
type ContentSearchBudget struct{ admitted int64 }

// Admit charges the full file size if it fits both the per-file and total limits.
func (b *ContentSearchBudget) Admit(size int64) bool {
	if size < 0 || size > FileLimit || size > 8*FileLimit-b.admitted {
		return false
	}

	b.admitted += size

	return true
}

// Match applies the same admission rule to a file already held in memory.
func (b *ContentSearchBudget) Match(text, query string) (*FileContentMatch, bool) {
	if !b.Admit(int64(len(text))) {
		return nil, true
	}

	return FirstContentMatch(text, query), false
}

// FileContentMatch describes the first matching line in a UTF-8 text file.
type FileContentMatch struct {
	Line    int    `json:"line"`
	Excerpt string `json:"excerpt"`
}

// FirstContentMatch accepts a lowercased literal query and bounds the excerpt
// without changing the casing or splitting UTF-8 characters in the source.
func FirstContentMatch(text, query string) *FileContentMatch {
	if query == "" || len(text) > FileLimit || !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return nil
	}

	n := 0
	for line := range strings.SplitSeq(text, "\n") {
		n++
		line = strings.TrimSuffix(line, "\r")
		lower := strings.ToLower(line)

		i := strings.Index(lower, query)
		if i < 0 {
			continue
		}

		start := utf8.RuneCountInString(lower[:i])
		r := []rune(line)
		lo, hi := max(0, start-40), min(len(r), start+utf8.RuneCountInString(query)+40)

		// Keep the search literal, but never render terminal controls in previews.
		excerpt := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\t' {
				return utf8.RuneError
			}

			return r
		}, string(r[lo:hi]))
		if lo > 0 {
			excerpt = "…" + excerpt
		}

		if hi < len(r) {
			excerpt += "…"
		}

		return &FileContentMatch{Line: n, Excerpt: excerpt}
	}

	return nil
}
