package archive

import (
	"archive/zip"
	"campfire/internal/shared/model"
	"context"
	"io"
)

// Inspect visits metadata only. ZIP has a seekable directory; sequential formats
// must consume member streams, but never write their contents to disk.
func Inspect(ctx context.Context, input io.ReaderAt, size int64, name string, maxEntries int, visit func(Entry) error) error {
	if model.ArchiveFormatForName(name) == model.ArchiveZIP {
		if size < 0 || size > model.FileTransferLimit {
			return archiveLimit("Archive exceeds its input size limit.")
		}

		src := contextReaderAt{ctx, input}

		snapshot, err := snapshotZIPDirectory(src, size, maxEntries)
		if err != nil {
			return err
		}

		z, err := zip.NewReader(snapshot, snapshot.Size())
		if err != nil {
			return err
		}

		for _, f := range z.File {
			if err := ctx.Err(); err != nil {
				return err
			}

			if f.Flags&0x2041 != 0 {
				return invalidArchive("Password-protected ZIP archives are not supported.")
			}

			if f.UncompressedSize64 > uint64(model.FileTransferLimit) {
				return archiveLimit("Archive member exceeds its size limit.")
			}

			if err := visit(Entry{Name: f.Name, Size: int64(f.UncompressedSize64), Mode: f.Mode(), Modified: f.Modified}); err != nil {
				return err
			}
		}

		return nil
	}

	return Unarchive(ctx, input, size, name, ReadLimits{MaxEntries: maxEntries, MaxBytes: 64 << 20, MaxDecodedTarBytes: 64 << 20}, func(e Entry, r io.Reader) error {
		if err := visit(e); err != nil {
			return err
		}

		_, err := io.CopyN(io.Discard, r, e.Size)

		return err
	})
}
