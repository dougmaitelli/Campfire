package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	extractionPool   = ".campfire-extractions"
	extractionPrefix = ".campfire-extraction-"
)

func lockScratchDir(path string, flags int) (*os.File, error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}

	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|flags); err != nil {
		_ = dir.Close()
		return nil, err
	}

	return dir, nil
}

func newExtractionBuffer(node string) (string, *os.File, error) {
	if node == "" {
		path, err := os.MkdirTemp("", extractionPrefix)
		return path, nil, err
	}

	pool := filepath.Join(node, extractionPool)
	if err := os.Mkdir(pool, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", nil, err
	}

	// Startup must not inspect a new buffer between mkdir and taking its lease.
	parent, err := lockScratchDir(pool, 0)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = parent.Close() }()

	path, err := os.MkdirTemp(pool, extractionPrefix)
	if err != nil {
		return "", nil, err
	}

	lease, err := lockScratchDir(path, 0)
	if err != nil {
		_ = os.Remove(path)
		return "", nil, err
	}

	return path, lease, nil
}

// The old layout put MkdirTemp directories directly beside server roots. Never
// recurse into a directory on the strength of its prefix. Recognize only the
// decimal uint32 suffix used by MkdirTemp/CreateTemp and their flat payloads.
func extractionTempName(name, prefix string) bool {
	suffix, ok := strings.CutPrefix(name, prefix)
	if !ok || suffix == "" || len(suffix) > 1 && suffix[0] == '0' {
		return false
	}

	_, err := strconv.ParseUint(suffix, 10, 32)

	return err == nil
}

func recoverExtractionBuffers(node string) {
	entries, _ := os.ReadDir(node)
	for _, entry := range entries {
		if entry.IsDir() && extractionTempName(entry.Name(), extractionPrefix) {
			reapExtractionBuffer(filepath.Join(node, entry.Name()), true)
		}
	}

	pool, err := lockScratchDir(filepath.Join(node, extractionPool), 0)
	if err != nil {
		return
	}
	defer func() { _ = pool.Close() }()

	entries, _ = pool.ReadDir(-1)
	for _, entry := range entries {
		if entry.IsDir() && extractionTempName(entry.Name(), extractionPrefix) {
			reapExtractionBuffer(filepath.Join(pool.Name(), entry.Name()), false)
		}
	}
}

func reapExtractionBuffer(path string, legacy bool) {
	dir, err := lockScratchDir(path, unix.LOCK_NB)
	if err != nil {
		return // includes a lease held by a live extraction
	}
	defer func() { _ = dir.Close() }()

	files, err := dir.ReadDir(-1)
	if err != nil || legacy && len(files) == 0 {
		return // don't claim an empty, unidentified directory outside the pool
	}

	for _, file := range files {
		if !file.Type().IsRegular() || !extractionTempName(file.Name(), "entry-") {
			return
		}
	}

	for _, file := range files {
		_ = unix.Unlinkat(int(dir.Fd()), file.Name(), 0)
	}

	_ = os.Remove(path)
}
