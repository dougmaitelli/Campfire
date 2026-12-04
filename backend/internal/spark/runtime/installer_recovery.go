package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"campfire/internal/shared/limits"
)

var errInstallerRecovery = errors.New("installer container cleanup pending")

func readInstallerTail(dir string) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, "installer.log"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}

	if _, err = f.Seek(max(0, st.Size()-limits.LogCaptureBytes), io.SeekStart); err != nil {
		return nil, err
	}

	return io.ReadAll(io.LimitReader(f, limits.LogCaptureBytes))
}

// Persist responsibility for the named installer independently of the outer action.
func (m *Manager) markInstallerContainer(id string, e *entry, pending bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.InstallerCleanupPending = pending
	if err := m.persist(id, e); err != nil {
		e.InstallerCleanupPending = true
		return err
	}

	return nil
}

func installerMissing(output string) bool {
	msg := strings.ToLower(output)
	return strings.Contains(msg, "no such container") || strings.Contains(msg, "no such object")
}

// Called under the entry lock before admitting any work on its game directory.
// A killed Spark loses its CLI, not necessarily the container owned by Docker.
func (m *Manager) recoverInstaller(id string, e *entry) error {
	ctx, cancel := context.WithTimeout(m.ctx, 20*time.Second)
	defer cancel()

	name := container(id) + "-install"

	out, err := m.Docker.Run(ctx, nil, "stop", "--time", "5", name)
	if err != nil && !installerMissing(out) {
		return err
	}

	if err == nil {
		output, logErr := m.Docker.Run(ctx, nil, "logs", "--timestamps", "--tail", "2000", name)
		if logErr == nil {
			if err := writeAtomic(filepath.Join(m.root(id), "installer.log"), []byte(output), 0600); err != nil {
				return err
			}
		}

		out, err = m.Docker.Run(ctx, nil, "rm", "--force", name)
		if err != nil && !installerMissing(out) {
			return err
		}
	}

	e.InstallerCleanupPending, e.Status.Busy, e.Status.FileSystemBusy = false, false, false
	if err := m.persist(id, e); err != nil {
		e.InstallerCleanupPending, e.Status.Busy, e.Status.FileSystemBusy = true, true, true
		return err
	}

	return nil
}
