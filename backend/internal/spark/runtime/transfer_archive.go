package runtime

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"
)

type transferManifest struct {
	Version   int    `json:"version"`
	ID        string `json:"id"`
	ServerID  string `json:"server_id"`
	EmberID   string `json:"ember_id"`
	Installed bool   `json:"installed"`
}

var errTransferChecksum = errors.New("incoming transfer checksum mismatch")

// removeTransferStaging removes only this job's temporary output. Only the job's
// export/import task or cleanup after that task stops may call this.
func (m *Manager) removeTransferStaging(serverID, jobID string) error {
	root := m.root(serverID)

	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".transfer-stage-"+jobID+"-") {
			if err := m.removeTransferStage(m.ctx, filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		} else if strings.HasPrefix(entry.Name(), ".transfer-build-"+jobID+"-") {
			if err := fileops.RemoveRetiredTree(m.ctx, filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		}
	}

	return nil
}

type transferWriter struct {
	io.Writer
	written int64
}

func (w *transferWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > backupBytes-w.written {
		return 0, errors.New("transfer archive exceeds 100 GiB")
	}

	n, err := w.Writer.Write(data)
	w.written += int64(n)

	return n, err
}

func (m *Manager) exportTransfer(ctx context.Context, d model.Deployment, t *localTransfer) error {
	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	if err := m.removeTransferStaging(d.ServerID, t.ID); err != nil {
		return err
	}

	file, err := os.CreateTemp(m.root(d.ServerID), ".transfer-build-"+t.ID+"-")
	if err != nil {
		return err
	}

	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()

	hash := sha256.New()

	output := &transferWriter{Writer: io.MultiWriter(file, hash)}
	if err := encodeTransfer(ctx, output, m.root(d.ServerID), d, t.ID, t.Installed, nil); err != nil {
		return err
	}

	if err := file.Sync(); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	if err := os.Rename(file.Name(), m.transferArchive(d.ServerID, t.ID)); err != nil {
		return err
	}

	if err := syncBackupDirectory(m.root(d.ServerID)); err != nil {
		return err
	}

	t.Size, t.Digest, t.State = output.written, hex.EncodeToString(hash.Sum(nil)), model.JobStateReady

	return nil
}

// encodeTransfer streams a snapshot from a quiescent, private server directory.
func encodeTransfer(ctx context.Context, output *transferWriter, directory string, d model.Deployment, id string, installed bool, dataModes map[string]uint32) error {
	compressed := gzip.NewWriter(output)
	archive := tar.NewWriter(compressed)

	manifest, err := json.Marshal(transferManifest{Version: 1, ID: id, ServerID: d.ServerID, EmberID: d.Configuration.EmberID, Installed: installed})
	if err != nil {
		return err
	}

	if err := archive.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(manifest)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}

	if _, err := archive.Write(manifest); err != nil {
		return err
	}

	var total int64

	count := 0

	for _, name := range []string{"data", "backups"} {
		var modes map[string]uint32

		if name == "data" {
			modes = dataModes
		}

		root, err := os.OpenRoot(filepath.Join(directory, name))
		if errors.Is(err, os.ErrNotExist) && (name == "backups" || !installed) {
			if err := writeTransferRoot(archive, name, 0700, modes); err != nil {
				return err
			}

			continue
		}

		if err != nil {
			return err
		}

		err = transferTree(ctx, root, name, archive, &total, &count, modes)
		_ = root.Close()

		if err != nil {
			return err
		}
	}

	if err := archive.Close(); err != nil {
		return err
	}

	return compressed.Close()
}

func writeTransferRoot(archive *tar.Writer, prefix string, mode fs.FileMode, modes map[string]uint32) error {
	if override, ok := modes["."]; ok {
		mode = fs.FileMode(override)
	}

	return archive.WriteHeader(&tar.Header{Name: prefix + "/", Mode: int64(mode.Perm()), Typeflag: tar.TypeDir})
}

func transferTree(ctx context.Context, root *os.Root, prefix string, archive *tar.Writer, total *int64, count *int, modes map[string]uint32) error {
	return walkPublishedData(root.FS(), func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if name == "." {
			mode := fs.FileMode(0700)

			if prefix == "data" {
				info, err := entry.Info()
				if err != nil {
					return err
				}

				mode = info.Mode()
			}

			return writeTransferRoot(archive, prefix, mode, modes)
		}

		if prefix == "backups" && (entry.IsDir() || !backupName(name)) {
			if entry.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		*count++
		if *count > backupEntries || !filePath(name, false) {
			return errors.New("transfer tree exceeds entry or path limits")
		}

		if err := containedPath(root, name, false); err != nil {
			return err
		}

		file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}

		defer func() { _ = file.Close() }()

		info, err := file.Stat()
		if err != nil {
			return err
		}

		if !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("transfer cannot contain links or special files")
		}

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}

		header.Name, header.Mode = prefix+"/"+name, header.Mode&0777
		if mode, ok := modes[name]; ok {
			header.Mode = int64(mode & 0777)
		}

		header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""

		*total += header.Size
		if *total > backupBytes {
			return errors.New("transfer contents exceed 100 GiB")
		}

		if err := archive.WriteHeader(header); err != nil {
			return err
		}

		if info.Mode().IsRegular() {
			_, err = io.CopyN(archive, backupReader{ctx, file}, info.Size())
		}

		return err
	})
}

// The transfer fence and stopped containers give this job sole custody of
// these trees. Retire the quota before unlinking its data, including on replay.
func (m *Manager) removeTransferTree(ctx context.Context, parent, name string) error {
	directory := filepath.Join(parent, name)
	if name == "data" {
		return m.removeGameData(ctx, directory)
	}

	return fileops.RemoveRetiredTree(ctx, directory)
}

func (m *Manager) removeTransferStage(ctx context.Context, stage string) error {
	if err := m.removeGameData(ctx, filepath.Join(stage, "data")); err != nil {
		return err
	}

	return fileops.RemoveRetiredTree(ctx, stage)
}

func (m *Manager) importTransfer(ctx context.Context, d model.Deployment, e *entry, t *localTransfer) (result error) {
	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	if err := m.removeTransferStaging(d.ServerID, t.ID); err != nil {
		return err
	}

	file, err := os.Open(m.transferArchive(d.ServerID, t.ID))
	if err != nil {
		return err
	}

	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != t.Size {
		return errors.New("incoming transfer size mismatch")
	}

	hash := sha256.New()
	if _, err := io.Copy(hash, backupReader{ctx, file}); err != nil {
		return err
	}

	if hex.EncodeToString(hash.Sum(nil)) != t.Digest {
		return errTransferChecksum
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}

	stage, err := os.MkdirTemp(m.root(d.ServerID), ".transfer-stage-"+t.ID+"-")
	if err != nil {
		return err
	}

	defer func() { result = errors.Join(result, m.removeTransferStage(context.WithoutCancel(ctx), stage)) }()

	for _, name := range []string{"data", "backups"} {
		if err := os.Mkdir(filepath.Join(stage, name), 0700); err != nil {
			return err
		}
	}

	data := filepath.Join(stage, "data")
	if err := m.prepareQuota(ctx, data, d.Configuration.DiskMB); err != nil {
		return err
	}

	snapshot, err := extractTransfer(ctx, file, stage, d, t.ID, m.logicalDiskLimitMB(d.Configuration.DiskMB))
	if err != nil {
		return err
	}

	if snapshot.installed {
		if err := configure(data, d); err != nil {
			return err
		}

		// Start requires a cached image; fetch it before publishing the import.
		image := d.Configuration.Image

		_, found, err := m.containers().LookupImage(ctx, image)
		if err != nil {
			return fmt.Errorf("inspect destination runtime image %s: %w", image, err)
		}

		if !found {
			if err := m.pullImage(ctx, e, image); err != nil {
				return fmt.Errorf("prepare destination runtime image %s: %w", image, err)
			}
		}
	}

	if err := m.Ownership(data, d.Ember.User); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, data, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := filepath.WalkDir(stage, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if entry.IsDir() {
			return syncBackupDirectory(name)
		}

		return nil
	}); err != nil {
		return err
	}

	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return err
	}

	if state != "missing" {
		if err := m.containers().RemoveContainer(ctx, container(d.ServerID), false); err != nil {
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := snapshot.applyModes(ctx, stage); err != nil {
		return err
	}

	for _, name := range []string{"data", "backups"} {
		target := filepath.Join(m.root(d.ServerID), name)
		if err := m.removeTransferTree(ctx, m.root(d.ServerID), name); err != nil {
			return err
		}

		if err := os.Rename(filepath.Join(stage, name), target); err != nil {
			return err
		}
	}

	if err := syncBackupDirectory(m.root(d.ServerID)); err != nil {
		return err
	}

	t.Installed, t.State = snapshot.installed, model.JobStateImported

	return nil
}

type transferEntryMode struct {
	name string
	mode fs.FileMode
}

type extractedTransfer struct {
	installed bool
	modes     []transferEntryMode
}

// Keep staging traversable until configuration, ownership, quota and directory
// sync have finished. Apply final modes children first, syncing metadata via
// descriptors opened while the entries are still accessible.
func (s *extractedTransfer) applyModes(ctx context.Context, directory string) error {
	if len(s.modes) == 0 {
		return nil
	}

	sort.Slice(s.modes, func(i, j int) bool { return len(s.modes[i].name) > len(s.modes[j].name) })

	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	for _, entry := range s.modes {
		if err := ctx.Err(); err != nil {
			return err
		}

		f, err := root.Open(entry.name)
		if err != nil {
			return err
		}

		err = f.Chmod(entry.mode)
		if err == nil {
			err = f.Sync()
		}

		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}

	return nil
}

func extractTransfer(ctx context.Context, input io.Reader, directory string, d model.Deployment, transferID string, logicalLimitMB int64) (*extractedTransfer, error) {
	compressed, err := gzip.NewReader(backupReader{ctx, input})
	if err != nil {
		return nil, err
	}
	defer func() { _ = compressed.Close() }()

	archive := tar.NewReader(backupReader{ctx, compressed})

	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	first, err := archive.Next()
	if err != nil || first.Name != "manifest.json" || first.Typeflag != tar.TypeReg || first.Size < 1 || first.Size > 4096 {
		return nil, errors.New("invalid transfer manifest")
	}

	var manifest transferManifest
	if err := json.NewDecoder(archive).Decode(&manifest); err != nil {
		return nil, err
	}

	if manifest.Version != 1 || manifest.ID != transferID || manifest.ServerID != d.ServerID || manifest.EmberID != d.Configuration.EmberID {
		return nil, errors.New("transfer manifest identity mismatch")
	}

	seen := make(map[string]bool)
	snapshot := &extractedTransfer{installed: manifest.Installed}

	var (
		total, dataBytes int64
		copier           sparseFileCopier
	)

	for count := 0; ; count++ {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, err
		}

		name := header.Name
		if header.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}

		// Match the exporter: the archive namespace is not part of a game path.
		namespace, relative, _ := strings.Cut(name, "/")
		isData := namespace == "data" && filePath(relative, false)
		isBackup := namespace == "backups" && backupName(relative)

		isRoot := (name == "data" || name == "backups") && header.Typeflag == tar.TypeDir
		if count > backupEntries+2 || seen[name] || (!isData && !isBackup && !isRoot) || (header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir) || header.Size < 0 || header.Size > backupBytes-total {
			return nil, errors.New("invalid transfer archive entry")
		}

		seen[name] = true

		if isBackup && header.Typeflag != tar.TypeReg {
			return nil, errors.New("completed backups must be regular files")
		}

		total += header.Size
		if isData {
			dataBytes += header.Size
		}

		if logicalLimitMB > 0 && dataBytes > logicalLimitMB<<20 {
			return nil, errors.New("incoming game data exceeds allocation")
		}

		if header.Typeflag == tar.TypeDir {
			if header.Size != 0 {
				return nil, errors.New("invalid transfer directory")
			}

			if err := root.MkdirAll(name, 0700); err != nil {
				return nil, err
			}

			if mode := fs.FileMode(header.Mode) & 0777; mode != 0700 {
				snapshot.modes = append(snapshot.modes, transferEntryMode{name, mode})
			}

			continue
		}

		if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
			return nil, err
		}

		// Ownership and Ember configuration may need to open a file before
		// publication, even when its final mode grants no owner read access.
		if mode := fs.FileMode(header.Mode) & 0777; mode&0400 == 0 {
			snapshot.modes = append(snapshot.modes, transferEntryMode{name, mode})
			header.Mode |= 0400
		}

		if err := writeTransferEntry(root, name, archive, header, &copier); err != nil {
			return nil, err
		}
	}

	return snapshot, nil
}

func writeTransferEntry(root *os.Root, name string, archive io.Reader, header *tar.Header, copier *sparseFileCopier) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	if err := copier.copy(file, archive, header.Size); err != nil {
		return err
	}

	if err := file.Chmod(fs.FileMode(header.Mode) & 0777); err != nil {
		return err
	}

	return file.Sync()
}
