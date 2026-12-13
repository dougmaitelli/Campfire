package runtime

import (
	"os"

	"campfire/internal/spark/runtime/fileops"
)

func (m *Manager) newFileOperations(scratch string) *fileops.Manager {
	return fileops.New(fileops.Host{
		TemporaryDirectory: scratch,
		ArchiveChanged:     m.folderSizes.Invalidate,
		FileOwner:          func(file *os.File, user string) error { return m.FileOwner(file, user) },
		LogicalDiskLimitMB: m.logicalDiskLimitMB,
	})
}
