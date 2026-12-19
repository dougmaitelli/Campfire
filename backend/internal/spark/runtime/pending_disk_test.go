package runtime

import (
	"campfire/internal/shared/model"
	"context"
	"errors"
	"testing"
)

type pendingQuota struct{ limit int64 }

func (q *pendingQuota) Prepare(_ context.Context, _ string, mb int64) error { q.limit = mb; return nil }
func (q *pendingQuota) Verify(_ context.Context, _ string, mb int64) error {
	if mb != q.limit {
		return errors.New("quota mismatch")
	}

	return nil
}

func TestPendingDiskSurvivesBackup(t *testing.T) {
	d := readyRuntimeFixture()
	d.Configuration.DiskMB = 16
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	q := &pendingQuota{}
	m.Quota = q
	m.Docker = &fakeDocker{states: make(map[string]string)}
	m.Ownership = func(string, string) error { return nil }
	awaitOperation(t, m, d, "install", "install")
	awaitOperation(t, m, d, "start", "start")
	d.Configuration.DiskMB = 32

	s := awaitBackup(t, m, d, model.RuntimeRequest{Action: model.ServerActionBackup, OperationID: "snapshot"})
	if s.Error != "" || s.RunningResources == nil || s.RunningResources.DiskMB == nil || *s.RunningResources.DiskMB != 16 {
		t.Fatalf("lost applied quota after live backup: %+v", s)
	}
	// Remembered limits must still be verified against the volume.
	q.limit = 8

	s, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
	if err != nil || s.RunningResources == nil || s.RunningResources.DiskMB != nil {
		t.Fatal(s, err)
	}
}
