package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"
)

// Arm the selected software scan when the native provider declines to account
// for the volume. Its second cancellation checkpoint is the first child:
// the scanner has listed the parent but has not yet opened that child.
type rotatingDiskQuota struct {
	accountingQuota
	rotateAt int
	walk     *rotatingDiskContext
}

func (q *rotatingDiskQuota) DiskUsage(ctx context.Context, directory string) (int64, error) {
	used, err := q.accountingQuota.DiskUsage(ctx, directory)
	if q.reads == q.rotateAt {
		q.walk.remaining.Store(2)
	}

	return used, err
}

type rotatingDiskContext struct {
	context.Context
	remaining atomic.Int32
	rotate    func()
}

func (c *rotatingDiskContext) Err() error {
	if c.remaining.Add(-1) == 0 {
		c.rotate()
	}

	return c.Context.Err()
}

func TestSteamUpdateRetainedDataRotation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		directory bool
		upload    bool
		scan      int
		oversized bool
	}{
		{name: "live file", scan: 1},
		{name: "live directory", directory: true, scan: 1},
		{name: "live excess after rotation", scan: 1, oversized: true},
		{name: "stopped file", scan: 2},
		{name: "stopped directory", directory: true, scan: 2},
		{name: "stopped expiring upload", upload: true, scan: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, d := fileTestManager(t)
			d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 896660}
			d.Configuration.DiskMB = 1
			name := container(d.ServerID)
			docker := &fakeDocker{states: map[string]string{name: "running"}}
			m.containerHost = steamTestHost{dockerHost{docker}, true}
			m.Ownership = func(string, string) error { return nil }

			volume := filepath.Join(m.root(d.ServerID), "data")
			rotating := filepath.Join(volume, "autosave.tmp")

			var err error

			if tc.upload {
				var started model.FileResult

				started, err = m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationUploadBegin, Path: "incoming", Revision: "absent", Size: -1})
				rotating = filepath.Join(volume, fileops.UploadStagingPrefix+started.UploadID)
			} else if tc.directory {
				err = os.Mkdir(rotating, 0700)
			} else {
				err = os.WriteFile(rotating, []byte("temporary"), 0600)
			}

			if err != nil {
				t.Fatal(err)
			}

			if tc.oversized {
				world := filepath.Join(volume, "world")
				if err := os.WriteFile(world, nil, 0600); err != nil {
					t.Fatal(err)
				}

				if err := os.Truncate(world, (1<<20)+1); err != nil {
					t.Fatal(err)
				}
			}

			ctx := &rotatingDiskContext{Context: t.Context(), rotate: func() {
				if tc.upload {
					m.expireIdleUploads(time.Now().Add(time.Hour))
					return
				}

				if err := os.Remove(rotating); err != nil {
					t.Fatal(err)
				}
			}}
			m.Quota = &rotatingDiskQuota{accountingQuota: accountingQuota{DiskQuota: fakeQuota{}, err: errProjectAccountingUnavailable}, rotateAt: tc.scan, walk: ctx}

			err = m.reinstallMode(ctx, d, &entry{Installed: true}, model.ServerActionUpdate, false)

			if _, statErr := os.Lstat(rotating); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("autosave did not rotate during scan: %v", statErr)
			}

			switch {
			case tc.oversized:
				if err == nil || err.Error() != "server data exceeds its disk allocation" || docker.states[name] != "running" {
					t.Fatalf("remaining excess must reject update before stop: %v, state %q", err, docker.states[name])
				}
			case tc.scan == 2 && !tc.upload:
				if !errors.Is(err, os.ErrNotExist) || docker.states[name] != "exited" {
					t.Fatalf("stopped check must reject an incomplete count: %v, state %q", err, docker.states[name])
				}
			default:
				if err != nil {
					t.Fatalf("retained data rotation prevented update: %v", err)
				}
			}
		})
	}
}
