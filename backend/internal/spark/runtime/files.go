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

func configure(directory string, d model.Deployment) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	for _, config := range d.Ember.Configs {
		if !model.SafePath(config.Path) {
			return errors.New("unsafe configuration path")
		}

		if err := configParents(root, config.Path, config.Create); err != nil {
			return err
		}

		file, err := root.OpenFile(config.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil && (!config.Create || !errors.Is(err, os.ErrNotExist)) {
			return err
		}

		old := []byte{}

		if file != nil {
			info, err := file.Stat()
			if err != nil || !info.Mode().IsRegular() {
				_ = file.Close()
				return errors.New("configuration must be a regular file")
			}

			var readErr error

			old, readErr = io.ReadAll(io.LimitReader(file, (1<<20)+1))
			_ = file.Close()

			if readErr != nil {
				return readErr
			}
		} else if config.Parser == model.ConfigParserJSON || config.Parser == model.ConfigParserYAML {
			old = []byte("{}")
		}

		if len(old) > 1<<20 {
			return errors.New("configuration file too large")
		}

		var updated []byte

		err = nil

		values := make(map[string]string, len(config.Values))

		env := environment(d)

		if config.Parser != model.ConfigParserJSON && config.Parser != model.ConfigParserYAML {
			remaining := 1 << 20
			for key, value := range config.Values {
				expanded, err := renderBounded(value, env, remaining)
				if err != nil {
					return err
				}

				values[key] = expanded
				remaining -= len(expanded)
			}
		}

		switch config.Parser {
		case model.ConfigParserProperties:
			lines := strings.Split(string(old), "\n")
			for i, line := range lines {
				key, _, ok := strings.Cut(line, "=")
				if ok {
					key = strings.TrimSpace(key)
					if value, found := values[key]; found {
						if strings.ContainsAny(value, "\r\n") {
							return errors.New("invalid properties value")
						}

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
				if strings.ContainsAny(values[key], "\r\n") {
					return errors.New("invalid properties value")
				}

				lines = append(lines, key+"="+values[key])
			}

			updated = []byte(strings.Join(lines, "\n"))
		case model.ConfigParserJSON, model.ConfigParserYAML:
			updated, err = structuredConfig(old, config, env)
		case model.ConfigParserINI:
			updated, err = iniConfig(old, values)
		case model.ConfigParserFile:
			updated, err = textConfig(old, values)
		default:
			return errors.New("unsupported configuration parser")
		}

		if err != nil {
			return err
		}

		if len(updated) > 1<<20 {
			return errors.New("rewritten configuration exceeds 1 MiB")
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
	}

	return nil
}
