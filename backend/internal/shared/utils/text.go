package utils

import "strings"

// NormalizeCRLF converts Windows line endings to LF, preserving all other bytes.
func NormalizeCRLF(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}
