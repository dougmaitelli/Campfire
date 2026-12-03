package agent

import (
	"testing"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

func TestFileAdmissionRejectsUnknownRatherThanExecutingInline(t *testing.T) {
	var c fileCoordinator
	for _, q := range []*model.FileRequest{nil, {Operation: "future-operation"}} {
		release, problem := c.admit(protocol.Command{Name: protocol.ServerFiles, Files: q})
		if release != nil || problem == nil || problem.Code != protocol.CommandErrorCode(model.FileInvalid) {
			t.Fatal("unknown operation was not rejected", problem)
		}
	}
}

func TestFileWalkAdmissionBoundsWorkersAndFencesMaintenance(t *testing.T) {
	var walks fileCoordinator

	cmd := func(id string) protocol.Command {
		return protocol.Command{Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: id, Operation: model.FileOperationChmod, Recursive: true}}
	}

	releases := make([]func(), 0, 4)

	for _, id := range []string{"a", "b", "c", "d"} {
		release, refusal := walks.admit(cmd(id))
		if refusal != nil || release == nil {
			t.Fatal("unexpected refusal", id)
		}

		releases = append(releases, release)
	}

	for _, blocked := range []protocol.Command{cmd("a"), cmd("e"), {Name: protocol.UpdateSpark}, {Name: protocol.PruneSpark}, {Name: protocol.ReinstallSpark}} {
		if _, refusal := walks.admit(blocked); refusal == nil {
			t.Fatal("unexpected admission", blocked.Name)
		}
	}

	// Polling or cancelling an already running session needs no worker slot.
	for _, op := range []model.FileOperation{model.FileOperationExtractStatus, model.FileOperationExtractCancel, model.FileOperationCompressStatus, model.FileOperationCompressCancel} {
		cmd := protocol.Command{Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "e", Operation: op}}
		if release, refusal := walks.admit(cmd); refusal != nil || release != nil {
			t.Fatalf("session control %s was not admitted inline: %v", op, refusal)
		}
	}

	for _, release := range releases {
		release()
	}

	if _, refusal := walks.admit(protocol.Command{Name: protocol.UpdateSpark}); refusal != nil {
		t.Fatal("maintenance still blocked")
	}

	release, refusal := walks.admit(cmd("a"))
	if refusal != nil || release == nil {
		t.Fatal("reservation leaked")
	}

	release()
}
