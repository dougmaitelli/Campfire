package runtime

import (
	"context"
	"errors"
	"os"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// CanUpdate requires all asynchronous work, uploads and transfer fences to be idle.
// Agent RPCs are serialized, so no new operation can begin during the update RPC.
func (m *Manager) CanUpdate() error {
	m.mu.Lock()
	if m.closed || len(m.transferTasks) > 0 {
		m.mu.Unlock()
		return errors.New("wait for active Spark operations before updating")
	}

	entries := make([]*entry, 0, len(m.entries))
	for _, entry := range m.entries {
		entries = append(entries, entry)
	}
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
	defer cancel()

	for _, entry := range entries {
		entry.mu.Lock()
		entry.expireUploads(time.Now())
		err := entry.drainFolderWalk(ctx)
		busy := err != nil || entry.searching || entry.Status.Busy || entry.files.ActiveUploads() || len(entry.backupUploads) > 0 || m.fileOperations.Active(entry.Status.ServerID)
		entry.mu.Unlock()

		if busy {
			return errors.New("wait for server operations and uploads before updating Spark")
		}
	}

	items, err := os.ReadDir(m.Directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	for _, item := range items {
		if !item.IsDir() || !utils.IsValidResourceID(item.Name()) {
			continue
		}

		transfer, err := m.localTransfer(item.Name())
		if err != nil {
			return err
		}

		if transfer != nil && transfer.State != model.JobStateActive && transfer.State != model.JobStateReleased && transfer.State != model.JobStateRetired && transfer.State != model.JobStateDiscarded {
			return errors.New("finish the server transfer before updating Spark")
		}
	}

	return nil
}
