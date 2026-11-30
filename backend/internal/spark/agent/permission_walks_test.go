package agent

import (
	"testing"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

func TestPermissionWalkAdmissionBoundsWorkersAndFencesMaintenance(t *testing.T) {
	var walks permissionWalks

	cmd := func(id string) protocol.Command {
		return protocol.Command{Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: id, Operation: model.FileOperationChmod, Recursive: true}}
	}

	releases := make([]func(), 0, 4)

	for _, id := range []string{"a", "b", "c", "d"} {
		release, ok := walks.admit(cmd(id))
		if !ok || release == nil {
			t.Fatal("unexpected refusal", id)
		}

		releases = append(releases, release)
	}

	for _, blocked := range []protocol.Command{cmd("a"), cmd("e"), {Name: protocol.UpdateSpark}, {Name: protocol.PruneSpark}, {Name: protocol.ReinstallSpark}} {
		if _, ok := walks.admit(blocked); ok {
			t.Fatal("unexpected admission", blocked.Name)
		}
	}

	for _, release := range releases {
		release()
	}

	if _, ok := walks.admit(protocol.Command{Name: protocol.UpdateSpark}); !ok {
		t.Fatal("maintenance still blocked")
	}

	release, ok := walks.admit(cmd("a"))
	if !ok || release == nil {
		t.Fatal("reservation leaked")
	}

	release()
}
