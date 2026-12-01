package agent

import (
	"campfire/internal/shared/protocol"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticsLogsExcludeAttributesAndLimitTail(t *testing.T) {
	h := &diagnosticLogs{}
	l := slog.New(h).With("password", "must-not-leave-node").WithGroup("extra")
	l.Info("unreviewed message")

	for range 52 {
		l.Warn("Spark disconnected; retrying", "error", "private detail")
	}

	lines := h.snapshot()

	body, _ := json.Marshal(lines)
	if len(lines) != 50 || strings.Contains(string(body), "must-not") || strings.Contains(string(body), "private") || strings.Contains(string(body), "unreviewed") {
		t.Fatal("unsafe or unbounded log projection")
	}
}
func TestDiagnosticsNegotiationAndSkew(t *testing.T) {
	s := &ConfigurationStore{Directory: t.TempDir()}
	cmd := protocol.Command{ID: "probe", Name: protocol.DiagnoseSpark, Deadline: time.Now().Add(-time.Hour)}

	r := s.executeNegotiated(t.Context(), "node", cmd, nil)
	if r.Error == nil || r.Error.Code != protocol.ErrorUnsupportedCapability {
		t.Fatal(r)
	}

	r = s.executeNegotiated(t.Context(), "node", cmd, []string{protocol.CapabilityDiagnostics})
	if r.Error != nil || r.Diagnostics == nil || r.Diagnostics.ClockMS <= 0 || r.Diagnostics.MemoryTotalBytes == nil || r.Diagnostics.Load1 == nil {
		t.Fatal(r)
	}
}
