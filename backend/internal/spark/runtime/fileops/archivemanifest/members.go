package archivemanifest

import (
	"campfire/internal/spark/runtime/fileops/gamepath"
	"fmt"
	"io/fs"
	"strings"

	"campfire/internal/shared/model"
)

func failure(code model.FileErrorCode, message string) error {
	return &model.FileError{Code: code, Message: message}
}

// Members shares member safety and expansion checks, not orchestration.
// Interactive extraction separately counts implicit parents in its result limit.
type Members struct {
	seen         map[string]bool
	count, limit int
	total, bytes int64
}

// NewMembers initializes per-archive entry and expanded-byte budgets.
func NewMembers(limit int, bytes int64) *Members {
	return &Members{seen: make(map[string]bool), limit: limit, bytes: bytes}
}

// Accept returns an empty name for a harmless archive-root directory header.
func (a *Members) Accept(name string, size int64, mode fs.FileMode) (string, error) {
	a.count++
	if a.count > a.limit || size > a.bytes-a.total {
		return "", failure(model.FileLimitExceeded, "Archive exceeds its expansion size or entry limit. Completed entries were kept.")
	}

	name = strings.TrimSuffix(name, "/")
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}

	if (name == "" || name == ".") && mode.IsDir() && size == 0 {
		return "", nil
	}

	if !gamepath.Valid(name, false) || (!mode.IsDir() && !mode.IsRegular()) || size < 0 || (mode.IsDir() && size != 0) {
		return "", failure(model.FileInvalid, "Archive contains unsafe or unsupported entries.")
	}

	if a.seen[name] {
		return "", failure(model.FileInvalid, fmt.Sprintf("Archive contains duplicate path %q. Completed entries were kept; rename or remove duplicate entries and try again.", name))
	}

	a.seen[name] = true
	a.total += size

	return name, nil
}
