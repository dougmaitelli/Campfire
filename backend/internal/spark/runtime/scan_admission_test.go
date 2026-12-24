package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func TestScanCancelledBeforeRegistration(t *testing.T) {
	m, d := fileTestManager(t)

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}
	// The request passed Files' initial context check but was cancelled
	// while waiting for the entry lock. It must not compete for a slot.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	e.searching = true

	q := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationSearch, Path: ".", Query: "config"}
	if _, err := m.scanFiles(ctx, d, e, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}

	if !e.searching {
		t.Fatal("cancelled scan released another search")
	}
}

func TestScanErrorReleasesReservation(t *testing.T) {
	m, d := fileTestManager(t)

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	for _, op := range []model.FileOperation{model.FileOperationSearch, model.FileOperationDiskUsage} {
		q := model.FileRequest{ServerID: d.ServerID, Operation: op, Path: "../bad", Query: "config"}
		if _, err := m.Files(t.Context(), d, q); err == nil {
			t.Fatalf("%s accepted invalid path", op)
		}

		if e.searching || e.measurement != nil || len(m.measurementSlots) != 0 {
			t.Fatalf("%s leaked reservation", op)
		}

		q.Path = "."
		if _, err := m.Files(t.Context(), d, q); err != nil {
			t.Fatalf("%s retry: %v", op, err)
		}
	}
}

func TestScanMeasurementContentionAndDrain(t *testing.T) {
	m, d := fileTestManager(t)

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	q := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationDiskUsage, Path: "."}
	busy := func() {
		t.Helper()
		_, err := m.Files(t.Context(), d, q)

		var failure *model.FileError
		if !errors.As(err, &failure) || failure.Code != model.FileBusy {
			t.Fatalf("want busy, got %v", err)
		}
	}

	for range cap(m.measurementSlots) {
		m.measurementSlots <- struct{}{}
	}

	busy()

	if len(m.measurementSlots) != cap(m.measurementSlots) || e.measurement != nil {
		t.Fatal("capacity rejection changed ownership")
	}

	for range cap(m.measurementSlots) {
		<-m.measurementSlots
	}

	walk, release, err := m.acquireScan(t.Context(), e, q)
	if err != nil {
		t.Fatal(err)
	}
	// Spare global capacity must not allow a second walk on this entry.
	busy()

	if _, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationSearch, Path: ".", Query: "config"}); err != nil {
		t.Fatal(err)
	}

	if len(m.measurementSlots) != 1 || e.measurement == nil {
		t.Fatal("lost active measurement")
	}

	released := make(chan struct{})

	go func() { <-walk.Done(); release(); close(released) }()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	e.mu.Lock()
	err = e.drainFolderWalk(ctx)
	e.mu.Unlock()

	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-released:
	case <-ctx.Done():
		t.Fatal("release blocked")
	}

	if e.measurement != nil || len(m.measurementSlots) != 0 {
		t.Fatal("drain leaked measurement")
	}

	if _, err := m.Files(t.Context(), d, q); err != nil {
		t.Fatal(err)
	}
}
