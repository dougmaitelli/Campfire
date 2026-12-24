package rpc

import (
	"strings"
	"testing"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

func TestRejectMismatchedAcknowledgements(t *testing.T) {
	if _, err := Status(protocol.CommandResponse{Status: &model.RuntimeStatus{ServerID: "other"}}, nil, "game"); err == nil {
		t.Error("accepted another server's status")
	}

	if _, err := Files(protocol.CommandResponse{Files: &model.FileResult{ServerID: "other"}}, nil, "game"); err == nil {
		t.Error("accepted another server's files")
	}

	if _, err := Receipt(protocol.CommandResponse{Receipt: &model.ConfigurationReceipt{ServerID: "other", Revision: strings.Repeat("a", 64)}}, nil, "game"); err == nil {
		t.Error("accepted another server's receipt")
	}

	if _, err := Receipt(protocol.CommandResponse{Receipt: &model.ConfigurationReceipt{ServerID: "game", Revision: "short"}}, nil, "game"); err == nil {
		t.Error("accepted short revision")
	}

	if _, err := Prune(protocol.CommandResponse{Prune: &model.PruneResult{Images: -1}}, nil); err == nil {
		t.Error("accepted negative count")
	}

	for _, job := range []model.JobResult{
		{ID: "other", ServerID: "game"},
		{ID: "job", ServerID: "other"},
		{ID: "job", ServerID: "game", Offset: 2, Size: 1},
		{ID: "job", ServerID: "game", Size: 101 << 30},
		{ID: "job", ServerID: "game", Error: strings.Repeat("x", 1025)},
	} {
		if _, err := Job(protocol.CommandResponse{Job: &job}, nil, "job", "game"); err == nil {
			t.Errorf("accepted bad job: %+v", job)
		}
	}

	reply := protocol.CommandResponse{SparkVersion: "old"}
	if Update(reply, nil, "new") == nil || Reinstall(reply, nil, "new") == nil {
		t.Error("accepted stale Spark version")
	}
}
