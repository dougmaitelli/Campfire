package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"
)

func writeAtomic(path string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	file, err := os.CreateTemp(filepath.Dir(path), ".campfire-*")
	if err != nil {
		return err
	}

	defer func() { _ = os.Remove(file.Name()) }()

	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}

	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}

	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	return os.Rename(file.Name(), path)
}

func (m *Manager) ownership(directory, user string) error {
	uid, gid, err := m.namespace.gameOwner(user)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	return filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}

		if !entry.IsDir() && !entry.Type().IsRegular() {
			return errors.New("server contains special files")
		}

		// An injected host without ownership mapping can validate the tree
		// without read access to the contents of every game file.
		if m.chown == nil {
			return nil
		}

		rel, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}

		file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}

		defer func() { _ = file.Close() }()

		info, err := file.Stat()
		if err != nil {
			return err
		}

		if !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("server contains special files")
		}

		return m.chown(file, uid, gid)
	})
}

type diskScan func(context.Context, string, int64) error

func diskCheck(ctx context.Context, directory string, limitMB int64) error {
	return scanDisk(ctx, directory, limitMB, false)
}

func liveDiskCheck(ctx context.Context, directory string, limitMB int64) error {
	return scanDisk(ctx, directory, limitMB, true)
}

func scanDisk(ctx context.Context, directory string, limitMB int64, ignoreVanished bool) error {
	if limitMB == 0 {
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	root, err := openQuotaDir(filepath.Clean(directory))
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	remaining := limitMB << 20

	return fileops.WalkVolumeFileSizes(ctx, root, ignoreVanished, func(size int64) error {
		if size > remaining {
			return errors.New("server data exceeds its disk allocation")
		}

		remaining -= size

		return nil
	})
}

func validateConfiguration(directory string, d model.Deployment) error {
	return processConfiguration(directory, d, false)
}

func configure(directory string, d model.Deployment) error {
	return processConfiguration(directory, d, true)
}

func processConfiguration(directory string, d model.Deployment, apply bool) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	configs := d.Ember.Configs
	if len(configs) == 0 {
		return nil
	}

	// A managed file cannot also be a parent, even if both paths are
	// missing and would otherwise pass their individual creation checks.
	last := make(map[string]int, len(configs))
	for i, config := range configs {
		if !model.SafePath(config.Path) || !filePath(config.Path, false) {
			return errors.New("unsafe configuration path")
		}

		last[config.Path] = i
	}

	for name := range last {
		for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
			if _, exists := last[parent]; exists {
				return errors.New("configuration parent is also a managed file")
			}
		}
	}

	env := environment(d)
	// During preflight, later rules for the same path must see the result
	// of earlier ones. Retain only outputs that will be read again.
	preview := make(map[string][]byte)
	for i, config := range configs {
		old, exists := preview[config.Path]
		if !exists {
			old, err = readConfiguration(root, config)
			if err != nil {
				return err
			}
		}

		updated, err := renderConfiguration(old, config, env)
		if err != nil {
			return err
		}

		if len(updated) > 1<<20 {
			return errors.New("rewritten configuration exceeds 1 MiB")
		}

		if apply {
			if err := writeConfiguration(root, config, updated); err != nil {
				return err
			}
		} else if i < last[config.Path] {
			preview[config.Path] = updated
		} else if exists {
			delete(preview, config.Path)
		}
	}

	return nil
}

func readConfiguration(root *os.Root, config model.ConfigFile) ([]byte, error) {
	if err := configParents(root, config.Path, config.Create); err != nil {
		return nil, err
	}

	file, err := root.OpenFile(config.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if !config.Create || !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}

		if config.Parser == model.ConfigParserJSON || config.Parser == model.ConfigParserYAML {
			return []byte("{}"), nil
		}

		return []byte{}, nil
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, errors.New("configuration must be a regular file")
	}

	old, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return nil, err
	}

	if len(old) > 1<<20 {
		return nil, errors.New("configuration file too large")
	}

	return old, nil
}

func renderConfiguration(old []byte, config model.ConfigFile, env map[string]string) ([]byte, error) {
	if config.Parser == model.ConfigParserJSON || config.Parser == model.ConfigParserYAML {
		return structuredConfig(old, config, env)
	}

	values := make(map[string]string, len(config.Values))
	remaining := 1 << 20

	for key, value := range config.Values {
		if err := model.ConfigKey(config.Parser, key); err != nil {
			return nil, err
		}

		expanded, err := renderBounded(value, env, remaining)
		if err != nil {
			return nil, err
		}

		if config.Parser == model.ConfigParserProperties && (strings.Contains(key, "=") || strings.ContainsAny(expanded, "\r\n\x00")) {
			return nil, errors.New("invalid properties replacement")
		}

		values[key] = expanded
		remaining -= len(expanded)
	}

	switch config.Parser {
	case model.ConfigParserProperties:
		lines := strings.Split(string(old), "\n")
		for i, line := range lines {
			key, _, ok := strings.Cut(line, "=")
			if ok {
				key = strings.TrimSpace(key)
				if value, found := values[key]; found {
					lines[i] = key + "=" + value
					delete(values, key)
				}
			}
		}

		keys := []string{}
		for key := range values {
			keys = append(keys, key)
		}

		sort.Strings(keys)

		for _, key := range keys {
			lines = append(lines, key+"="+values[key])
		}

		return []byte(strings.Join(lines, "\n")), nil
	case model.ConfigParserINI:
		return iniConfig(old, values)
	case model.ConfigParserFile:
		return textConfig(old, values)
	default:
		return nil, errors.New("unsupported configuration parser")
	}
}

func writeConfiguration(root *os.Root, config model.ConfigFile, updated []byte) error {
	if config.Create {
		if err := root.MkdirAll(filepath.Dir(config.Path), 0700); err != nil {
			return err
		}
	}

	temporary := filepath.Join(filepath.Dir(config.Path), ".campfire-"+rand.Text())

	output, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}

	_, writeErr := output.Write(updated)
	syncErr := output.Sync()

	closeErr := output.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		_ = root.Remove(temporary)
		return errors.Join(writeErr, syncErr, closeErr)
	}

	if err := root.Rename(temporary, config.Path); err != nil {
		_ = root.Remove(temporary)
		return err
	}

	return nil
}
