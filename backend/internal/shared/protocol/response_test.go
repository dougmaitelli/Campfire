package protocol

import (
	"testing"

	"campfire/internal/shared/model"
)

func TestCommandResponseHasExactlyOneResult(t *testing.T) {
	variants := []func(*CommandResponse){
		func(r *CommandResponse) { r.Diagnostics = &model.SparkDiagnostics{} },
		func(r *CommandResponse) { r.Prune = &model.PruneResult{} },
		func(r *CommandResponse) { r.SparkVersion = "v1" },
		func(r *CommandResponse) { r.Job = &model.JobResult{} },
		func(r *CommandResponse) { r.Files = &model.FileResult{} },
		func(r *CommandResponse) { r.Error = &CommandError{} },
		func(r *CommandResponse) { r.Receipt = &model.ConfigurationReceipt{} },
		func(r *CommandResponse) { r.Status = &model.RuntimeStatus{} },
	}

	if (CommandResponse{ID: "id"}).HasExactlyOneResult() {
		t.Fatal("ID alone is not a result")
	}

	for i, set := range variants {
		var single CommandResponse
		set(&single)

		if !single.HasExactlyOneResult() {
			t.Errorf("rejected single result: %+v", single)
		}

		for _, other := range variants[:i] {
			pair := single
			other(&pair)

			if pair.HasExactlyOneResult() {
				t.Errorf("accepted multiple results: %+v", pair)
			}
		}
	}
}
