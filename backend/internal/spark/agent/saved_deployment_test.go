package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/shared/model"
)

type absenceRuntime struct {
	permissionProbeRuntime
	confirmErr error
}

func (r *absenceRuntime) ConfirmServerAbsent(context.Context, string) error { return r.confirmErr }

func TestCommandsWithoutSavedDeployment(t *testing.T) {
	rt := &absenceRuntime{}
	store := &ConfigurationStore{Directory: t.TempDir(), Runtime: rt}

	for _, op := range []model.FileOperation{model.FileOperationBackupList, model.FileOperationBackupRead, model.FileOperationBackupDelete} {
		result, err := store.Files(t.Context(), "node", model.FileRequest{ServerID: "game", Operation: op})
		if err != nil || result.ServerID != "game" {
			t.Fatalf("retained %s: %+v, %v", op, result, err)
		}
	}

	_, err := store.Files(t.Context(), "node", model.FileRequest{ServerID: "game", Operation: model.FileOperationList})
	if fileErr, ok := errors.AsType[*model.FileError](err); !ok || fileErr.Code != model.FileNotFound {
		t.Fatalf("ordinary listing returned %v", err)
	}

	for action, want := range map[model.ServerAction]model.RuntimeState{model.ServerActionStatus: model.RuntimeStateNotInstalled, model.ServerActionDelete: model.RuntimeStateDeleted} {
		request := model.RuntimeRequest{ServerID: "game", Action: action}
		rt.confirmErr = errors.New("container inventory unavailable")

		if _, err := store.Action(t.Context(), "node", request); !errors.Is(err, rt.confirmErr) {
			t.Fatalf("%s reported absence without confirmation: %v", action, err)
		}

		rt.confirmErr = nil

		status, err := store.Action(t.Context(), "node", request)
		if err != nil || status.State != want || status.ServerID != "game" {
			t.Fatalf("%s after confirmed absence: %+v, %v", action, status, err)
		}
	}

	metrics, err := store.Action(t.Context(), "node", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionMetrics})
	if err != nil || metrics.State != model.RuntimeStateNotInstalled || metrics.Metrics == nil || metrics.Metrics.DiskError == "" || metrics.Metrics.ContainerError == "" {
		t.Fatalf("missing deployment metrics: %+v, %v", metrics, err)
	}

	if _, err := store.Action(t.Context(), "node", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionStart}); err == nil {
		t.Fatal("start succeeded without a deployment")
	}

	if err := store.streamConsole(t.Context(), "node", "game", nil); err == nil || err.Error() != "deliver server configuration first" {
		t.Fatalf("console without a deployment: %v", err)
	}

	for op, want := range map[model.JobOperation]model.JobState{model.JobOperationDiscard: model.JobStateAbsent, model.JobOperationRelease: model.JobStateReleased} {
		result, err := store.Job(t.Context(), "node", model.JobRequest{ServerID: "game", ID: "job", Operation: op})
		if err != nil || result.State != want || result.ServerID != "game" || result.ID != "job" {
			t.Fatalf("%s cleanup: %+v, %v", op, result, err)
		}
	}

	if _, err := store.Job(t.Context(), "node", model.JobRequest{ServerID: "game", Operation: model.JobOperationImport}); err == nil {
		t.Fatal("import succeeded without a deployment")
	}
}

func TestUnreadableSavedDeploymentReportsStorageFailure(t *testing.T) {
	store := &ConfigurationStore{Directory: t.TempDir(), Runtime: &absenceRuntime{}}
	// Reading a directory as a file fails even when the tests run as root.
	if err := os.MkdirAll(filepath.Join(store.Directory, "node", "game.json"), 0700); err != nil {
		t.Fatal(err)
	}

	for _, op := range []model.FileOperation{model.FileOperationList, model.FileOperationBackupList, model.FileOperationBackupRead, model.FileOperationBackupDelete} {
		_, err := store.Files(t.Context(), "node", model.FileRequest{ServerID: "game", Operation: op})
		if failure, ok := errors.AsType[*model.FileError](err); !ok || failure.Code != model.FileIO || failure.Message != errDeploymentUnreadable.Error() {
			t.Fatalf("%s: expected a path-free storage error, got %v", op, err)
		}
	}

	for _, action := range []model.ServerAction{model.ServerActionStatus, model.ServerActionDelete, model.ServerActionMetrics, model.ServerActionStart} {
		if _, err := store.Action(t.Context(), "node", model.RuntimeRequest{ServerID: "game", Action: action}); !errors.Is(err, errDeploymentUnreadable) {
			t.Fatalf("%s: expected storage error, got %v", action, err)
		}
	}

	for _, op := range []model.JobOperation{model.JobOperationDiscard, model.JobOperationRelease, model.JobOperationImport} {
		if _, err := store.Job(t.Context(), "node", model.JobRequest{ServerID: "game", Operation: op}); !errors.Is(err, errDeploymentUnreadable) {
			t.Fatalf("%s: expected storage error, got %v", op, err)
		}
	}

	if err := store.streamConsole(t.Context(), "node", "game", nil); !errors.Is(err, errDeploymentUnreadable) {
		t.Fatalf("console: expected storage error, got %v", err)
	}

	if store.savedGame("node", "game") {
		t.Fatal("authorized game integration for an unreadable deployment")
	}
}

func TestInvalidSavedDeploymentDoesNotPermitFallback(t *testing.T) {
	for _, name := range []string{"malformed", "wrong server", "wrong Spark"} {
		t.Run(name, func(t *testing.T) {
			store := &ConfigurationStore{Directory: t.TempDir(), Runtime: &absenceRuntime{}}
			path := filepath.Join(store.Directory, "node", "game.json")

			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}

			if name == "malformed" {
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				spark, server := "node", "other"
				if name == "wrong Spark" {
					spark, server = "other", "game"
				}

				d := deploymentFixture(spark, server)
				d.Configuration.GameIntegration = true

				if _, err := store.Deploy(t.Context(), spark, d); err != nil {
					t.Fatal(err)
				}

				if err := os.Rename(filepath.Join(store.Directory, spark, server+".json"), path); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := store.Files(t.Context(), "node", model.FileRequest{ServerID: "game", Operation: model.FileOperationBackupRead}); err == nil {
				t.Fatal("retained backup fallback allowed")
			}

			if _, err := store.Action(t.Context(), "node", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionMetrics}); err == nil {
				t.Fatal("reported metrics for an invalid deployment")
			}

			if _, err := store.Job(t.Context(), "node", model.JobRequest{ServerID: "game", Operation: model.JobOperationRelease}); err == nil {
				t.Fatal("reported a released transfer")
			}

			if store.savedGame("node", "game") {
				t.Fatal("authorized game integration for an invalid deployment")
			}
		})
	}
}
