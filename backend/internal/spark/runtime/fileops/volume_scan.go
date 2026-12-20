package fileops

import (
	"context"
	"errors"
	"io"
	"os"
)

// WalkVolumeFileSizes visits each regular file name on the pinned volume,
// including private names and hard links. It never opens a file for reading.
// A live scan may ignore names removed since readdir. Even on a stopped
// volume Spark can expire its own upload staging files at the root.
func WalkVolumeFileSizes(ctx context.Context, root *os.File, ignoreVanished bool, visit func(int64) error) error {
	w := volumeSizeWalk{root: root, ignoreVanished: ignoreVanished, visit: visit}
	return w.directory(ctx, root)
}

type volumeSizeWalk struct {
	root           *os.File
	ignoreVanished bool
	visit          func(int64) error
	legacyMount    string // mount ID if openat2 is unavailable
}

func (w *volumeSizeWalk) directory(ctx context.Context, dir *os.File) error {
	for {
		names, readErr := dir.Readdirnames(64)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}

			child, err := w.entry(dir, name)
			if err != nil {
				return err
			}

			if child != nil {
				err := w.directory(ctx, child)
				_ = child.Close()

				if err != nil {
					return err
				}
			}
		}

		if errors.Is(readErr, io.EOF) || (w.ignoreVanished && dir != w.root && errors.Is(readErr, os.ErrNotExist)) {
			return ctx.Err()
		}

		if readErr != nil {
			return readErr
		}
	}
}
