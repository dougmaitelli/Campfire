package runtime

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

// The first cancellation check is before admission, the next is in fileops.
// Pause the scan there so this test doesn't depend on disk speed or tree size.
type pausedSearchContext struct {
	context.Context
	checks atomic.Int32
	paused chan struct{}
	resume chan struct{}
}

func (c *pausedSearchContext) Err() error {
	if c.checks.Add(1) == 2 {
		close(c.paused)
		<-c.resume
	}

	return c.Context.Err()
}

func TestFilenameSearchDoesNotLockStatusOrAllowVolumeReplacement(t *testing.T) {
	m, d := fileTestManager(t)
	ctx := &pausedSearchContext{Context: t.Context(), paused: make(chan struct{}), resume: make(chan struct{})}
	q := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationSearch, Path: ".", Query: "config"}
	done := make(chan error, 1)

	go func() { _, err := m.Files(ctx, d, q); done <- err }()

	defer func() {
		close(ctx.resume)

		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	select {
	case <-ctx.paused:
	case <-time.After(3 * time.Second):
		t.Fatal("scan did not start")
	}

	checked := make(chan error, 1)

	go func() {
		_, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
		checked <- err
	}()

	select {
	case err := <-checked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("status blocked on search")
	}

	if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionDelete, OperationID: "delete-test"}); err == nil || !strings.Contains(err.Error(), "filename search") {
		t.Fatal("volume deletion not excluded", err)
	}

	if _, err := m.Files(t.Context(), d, q); err == nil {
		t.Fatal("second scan admitted")
	}
}
