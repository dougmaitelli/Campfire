package runtime

import (
	"errors"
	"testing"

	"campfire/internal/shared/model"
)

func TestFullBtrfsRescanRetriesProvisioning(t *testing.T) {
	for _, flags := range []uint64{3, 5, 7} {
		if err := checkQgroupStatus(1, flags); !errors.Is(err, errQgroupRescan) {
			t.Fatalf("full qgroup status %#x should retry: %v", flags, err)
		}
	}

	for _, flags := range []uint64{0, 9, 11} {
		if err := checkQgroupStatus(1, flags); err == nil || errors.Is(err, errQgroupRescan) {
			t.Fatalf("disabled or simple qgroup status %#x accepted as full quotas", flags)
		}
	}

	m, d := fileTestManager(t)
	q := &fakeQuota{err: quotaError(checkQgroupStatus(1, 3))}
	m.setInitialQuota(q, q.err)

	m.Ownership = func(string, string) error { return nil }
	if m.DiskQuotaSupported() {
		t.Fatal("reported enforcement while rescan was in progress")
	}

	if s := awaitOperation(t, m, d, "install", "during-rescan"); s.OperationState != model.OperationFailed || s.DiskQuotaErrorCode != model.RuntimeQuotaUnavailable || s.DiskQuotaEnforced {
		t.Fatal("installation proceeded without enforcement", s)
	}

	q.err = checkQgroupStatus(1, 1)

	if s := awaitOperation(t, m, d, "install", "after-rescan"); s.Error != "" || !s.DiskQuotaEnforced || !m.DiskQuotaSupported() {
		t.Fatal("installation did not recover after the rescan", s)
	}
}
