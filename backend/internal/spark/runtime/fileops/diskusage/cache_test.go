package diskusage

import (
	"campfire/internal/shared/model"
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func cacheFixture(q model.FileRequest) model.FileResult {
	return model.FileResult{ServerID: q.ServerID, Path: q.Path, Entries: []model.FileEntry{{Name: "log", Kind: model.FileKindFile, Size: 5}, {Name: "world", Kind: model.FileKindDirectory, FolderBytes: new(int64(9))}, {Name: "world/region", Kind: model.FileKindDirectory, FolderBytes: new(int64(9))}}}
}
func TestCacheFreshnessAndLiveListings(t *testing.T) {
	var c Cache

	q := model.FileRequest{ServerID: "a", Path: "."}
	calls := 0
	scan := func() (model.FileResult, error) { calls++; return cacheFixture(q), nil }

	measure := func(q model.FileRequest) model.FileResult {
		t.Helper()

		r, err := c.Measure(t.Context(), q, scan)
		if err != nil {
			t.Fatal(err)
		}

		return r
	}
	if r := measure(q); len(r.Entries) != 1 || r.Entries[0].Name != "world" {
		t.Fatal(r)
	}

	child := q

	child.Path = "world"
	if r := measure(child); len(r.Entries) != 1 || r.Entries[0].Name != "region" || calls != 1 {
		t.Fatal(r, calls)
	}

	c.Invalidate("b", "world/log")
	measure(q)

	if calls != 1 {
		t.Fatal("cross-server invalidation")
	}

	c.After(model.FileRequest{Operation: model.FileOperationRename, ServerID: "a", Path: "other", Destination: "world/x"}, &model.FileResult{}, nil)

	list := cacheFixture(q)
	list.Entries[0].Size = 75
	list.Entries[1].FolderBytes = nil
	c.Decorate(&list)

	if list.Entries[1].FolderBytes == nil || *list.Entries[1].FolderBytes != 9 || list.Entries[0].Size != 75 {
		t.Fatal(list)
	}

	measure(q)

	if calls != 2 {
		t.Fatal("did not refresh after mutation")
	}

	c.snapshots[0].at = time.Now().Add(-freshness)

	measure(q)

	if calls != 3 {
		t.Fatal("did not refresh after expiry")
	}
}
func TestCacheInFlight(t *testing.T) {
	var c Cache

	q := model.FileRequest{ServerID: "a", Path: "."}
	started, release := make(chan struct{}), make(chan struct{})

	var calls atomic.Int32

	scan := func() (model.FileResult, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}

		return cacheFixture(q), nil
	}

	done := make(chan struct{})
	go func() { defer close(done); _, _ = c.Measure(t.Context(), q, scan) }()

	<-started

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := c.Measure(ctx, q, scan); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}

	c.Invalidate("a", "log")
	close(release)
	<-done

	if calls.Load() != 1 {
		t.Fatal("duplicate scan")
	}

	_, _ = c.Measure(t.Context(), q, scan)
	if calls.Load() != 2 {
		t.Fatal("mutation during scan was lost")
	}
}

// Signal when the second requester is waiting on the in-flight scan.
type joinedContext struct {
	context.Context
	joined chan struct{}
}

func (ctx joinedContext) Done() <-chan struct{} { close(ctx.joined); return ctx.Context.Done() }

func TestViewersShareMeasurement(t *testing.T) {
	var c Cache

	q := model.FileRequest{ServerID: "a", Path: "."}
	started, release := make(chan struct{}), make(chan struct{})

	var calls atomic.Int32

	scan := func() (model.FileResult, error) {
		if calls.Add(1) == 1 {
			close(started)
		}

		<-release

		return cacheFixture(q), nil
	}
	results := make(chan model.FileResult, 2)

	measure := func(ctx context.Context) { r, _ := c.Measure(ctx, q, scan); results <- r }
	go measure(t.Context())

	<-started

	ctx := joinedContext{t.Context(), make(chan struct{})}
	go measure(ctx)

	select {
	case <-ctx.joined:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("did not join scan")
	}

	close(release)

	for range 2 {
		if r := <-results; len(r.Entries) != 1 || r.Entries[0].Name != "world" {
			t.Fatal(r)
		}
	}

	if calls.Load() != 1 {
		t.Fatal("performed more than one scan")
	}
}

func TestCachePartialAndBound(t *testing.T) {
	var c Cache

	q := model.FileRequest{ServerID: "s", Path: "."}
	calls := 0
	scan := func() (model.FileResult, error) { calls++; r := cacheFixture(q); r.Incomplete = true; return r, nil }
	_, _ = c.Measure(t.Context(), q, scan)
	q.Path = "world"

	_, _ = c.Measure(t.Context(), q, scan)
	if calls != 2 {
		t.Fatal("partial parent reused as complete subtree")
	}

	for i := range 2 * capacity {
		q.Path = fmt.Sprint(i)
		_, _ = c.Measure(t.Context(), q, scan)
	}

	if len(c.snapshots) != capacity {
		t.Fatal(len(c.snapshots))
	}
}
