//go:build !production

package devspark

import (
	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestRuntime(t *testing.T, sparks ...string) *Runtime {
	t.Helper()

	db, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	if len(sparks) == 0 {
		sparks = []string{"spark"}
	}

	registerTestSparks(t, db.ORM(), sparks...)

	r, err := Open(t.Context(), db.ORM(), Options{Directory: t.TempDir(), InstallInterval: time.Millisecond, InstallLines: []string{"Preparing files", "Installation complete"}, InstalledFiles: func(model.RuntimeConfiguration) map[string]string {
		return map[string]string{"server.jar": "installed"}
	}, StartLogs: func(model.RuntimeConfiguration) string { return "Server ready\n" }})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(r.Close)

	return r
}
func reopenRuntime(t *testing.T, r *Runtime) *Runtime {
	t.Helper()
	r.Close()

	next, err := Open(t.Context(), r.db, r.opts)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(next.Close)

	return next
}
func deployment(spark, id string) model.Deployment {
	return model.Deployment{ServerID: id, Configuration: model.RuntimeConfiguration{SparkID: spark, EmberID: "test-game", Image: "alpine:latest", MemoryMB: 512, CPULimit: 1}, Ember: model.RuntimeDefinition{Startup: "./server", WorkDir: "/home/container", User: "1000:1000", Installer: &model.Installer{Image: "alpine:latest", Entrypoint: "sh", Script: "echo installed"}}}
}
func deploy(t *testing.T, r *Runtime, d model.Deployment) {
	t.Helper()

	if _, err := r.Deploy(t.Context(), d.Configuration.SparkID, d); err != nil {
		t.Fatal(err)
	}
}
func action(t *testing.T, r *Runtime, spark string, q model.RuntimeRequest) model.RuntimeStatus {
	t.Helper()

	s, err := r.Action(t.Context(), spark, q)
	if err != nil {
		t.Fatalf("%s: %v", q.Action, err)
	}

	return s
}
func lifecycleAction(t *testing.T, r *Runtime, a model.ServerAction, op, content string) model.RuntimeStatus {
	t.Helper()
	return action(t, r, "spark", model.RuntimeRequest{ServerID: "game", Action: a, OperationID: op, Content: content})
}
func awaitIdle(t *testing.T, r *Runtime, spark, id string) model.RuntimeStatus {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	for {
		s, err := r.Action(ctx, spark, model.RuntimeRequest{ServerID: id, Action: model.ServerActionStatus})
		if err != nil {
			t.Fatal(err)
		}

		if !s.Busy {
			return s
		}

		select {
		case <-ctx.Done():
			t.Fatalf("operation did not finish: %+v", s)
		case <-time.After(time.Millisecond):
		}
	}
}
func awaitSuccess(t *testing.T, r *Runtime, spark, id string) model.RuntimeStatus {
	t.Helper()

	s := awaitIdle(t, r, spark, id)
	if s.OperationState != model.OperationSucceeded {
		t.Fatalf("operation failed: %+v", s)
	}

	return s
}
func completeInstall(t *testing.T, r *Runtime) model.RuntimeStatus {
	t.Helper()
	return awaitSuccess(t, r, "spark", "game")
}
func install(t *testing.T, r *Runtime, d model.Deployment) {
	t.Helper()
	deploy(t, r, d)
	action(t, r, d.Configuration.SparkID, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionInstall, OperationID: "install"})
	awaitSuccess(t, r, d.Configuration.SparkID, d.ServerID)
}
func awaitInstallerOutput(t *testing.T, r *Runtime) {
	t.Helper()

	deadline := time.Now().Add(4 * time.Second)

	for {
		s, err := r.Action(t.Context(), "spark", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionLogs})
		if err == nil && strings.Contains(s.Logs, "Preparing files") {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("installer did not emit its first line: %+v %v", s, err)
		}

		time.Sleep(time.Millisecond)
	}
}
func TestInstallerInterruptionRetryAndReplay(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	deploy(t, r, d)
	r.HoldNextInstall("game")
	lifecycleAction(t, r, model.ServerActionInstall, "held", "")
	awaitInstallerOutput(t, r)
	lifecycleAction(t, r, model.ServerActionKill, "interrupt", "")

	s := awaitIdle(t, r, "spark", "game")
	if s.State != model.RuntimeStateNotInstalled || s.OperationState != model.OperationInterrupted || s.ErrorCode != model.RuntimeOperationInterrupted {
		t.Fatalf("interrupted: %+v", s)
	}

	r = reopenRuntime(t, r)
	if got := lifecycleAction(t, r, model.ServerActionInstall, "held", ""); got.OperationState != model.OperationInterrupted || got.Busy {
		t.Fatalf("replayed interrupted install: %+v", got)
	}

	lifecycleAction(t, r, model.ServerActionInstall, "retry", "")
	completeInstall(t, r)

	r = reopenRuntime(t, r)
	if got := lifecycleAction(t, r, model.ServerActionInstall, "retry", ""); got.State != model.RuntimeStateStopped || got.OperationState != model.OperationSucceeded {
		t.Fatalf("replayed completed install: %+v", got)
	}
}
func TestConfigurationRequiresRestart(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	install(t, r, d)
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	initial := awaitIdle(t, r, "spark", "game")
	d.Configuration.MemoryMB *= 2
	deploy(t, r, d)

	pending := lifecycleAction(t, r, model.ServerActionStatus, "", "")
	if !pending.RestartRequired || pending.ActiveRevision != initial.ActiveRevision || pending.RunningResources == nil || pending.RunningResources.MemoryMB != 512 {
		t.Fatalf("staged revision changed active resources: %+v", pending)
	}

	lifecycleAction(t, r, model.ServerActionRestart, "apply", "")

	applied := awaitIdle(t, r, "spark", "game")
	if applied.RestartRequired || applied.ActiveRevision != model.ContainerRevision(d) || applied.RunningResources == nil || applied.RunningResources.MemoryMB != 1024 {
		t.Fatalf("restart did not apply configuration: %+v", applied)
	}
}

func TestSteamUpdateInterruptionFencesStartup(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	install(t, r, d)
	q := stageGameFile(t, r, "game", "save", "progress", 8)
	uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	awaitSuccess(t, r, "spark", "game")

	if _, err := r.Action(t.Context(), "spark", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionUpdate, OperationID: "unsafe"}); err == nil {
		t.Fatal("running non-Steam update accepted")
	}

	d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 90}
	deploy(t, r, d)
	r.HoldNextInstall("game")
	lifecycleAction(t, r, model.ServerActionUpdate, "update", "")

	deadline := time.Now().Add(4 * time.Second)
	for !lifecycleAction(t, r, model.ServerActionStatus, "", "").UpdateIncomplete {
		if time.Now().After(deadline) {
			t.Fatal("Steam update never entered its incomplete state")
		}

		time.Sleep(time.Millisecond)
	}

	awaitInstallerOutput(t, r)
	lifecycleAction(t, r, model.ServerActionKill, "cancel", "")

	if s := awaitIdle(t, r, "spark", "game"); !s.UpdateIncomplete || s.OperationState != model.OperationInterrupted {
		t.Fatalf("interrupted Steam update: %+v", s)
	}

	for _, a := range []model.ServerAction{model.ServerActionStart, model.ServerActionInstall, model.ServerActionRestart} {
		if _, err := r.Action(t.Context(), "spark", model.RuntimeRequest{ServerID: "game", Action: a, OperationID: "invalid-" + string(a)}); err == nil {
			t.Fatalf("%s admitted after incomplete update", a)
		}
	}

	lifecycleAction(t, r, model.ServerActionUpdate, "retry", "")

	if s := completeInstall(t, r); s.UpdateIncomplete {
		t.Fatal("retry did not clear update fence")
	}

	if got := uploadFileOp(t, r, model.FileOperationRead, model.FileRequest{ServerID: "game", Path: "save"}); string(got.Data) != "progress" {
		t.Fatalf("update lost save: %q", got.Data)
	}
}

func TestLogAlertsRetainSeparateExecutionEvidence(t *testing.T) {
	r := newTestRuntime(t)

	d := deployment("spark", "game")
	for phase, text := range map[model.LogPhase]string{model.LogInstallation: "Installation complete", model.LogRuntime: "Server ready"} {
		d.Ember.LogAlerts = append(d.Ember.LogAlerts, model.LogAlert{Title: text, Message: "Review output", Severity: model.LogWarning, Phase: phase, Any: []model.LogMatch{{Value: text}}})
	}

	install(t, r, d)
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	awaitSuccess(t, r, "spark", "game")

	deadline := time.Now().Add(4 * time.Second)

	var s model.RuntimeStatus
	for {
		s = lifecycleAction(t, r, model.ServerActionStatus, "", "")
		if s.LogObservation != nil && len(s.LogObservation.Alerts) >= 2 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("missing installer or runtime observation: %+v", s.LogObservation)
		}

		time.Sleep(time.Millisecond)
	}

	seen := map[model.LogPhase]string{}
	for _, alert := range s.LogObservation.Alerts {
		if seen[alert.Phase] != "" || alert.ExecutionID == "" || alert.ExecutionID != s.LogObservation.Executions[alert.Phase] {
			t.Fatalf("invalid alert identity: %+v", alert)
		}

		seen[alert.Phase] = alert.ExecutionID
	}

	if len(seen) != 2 || seen[model.LogRuntime] == seen[model.LogInstallation] {
		t.Fatalf("mixed installer and game alerts: %+v", s.LogObservation)
	}
}

func TestCloseDuringInstallationKeepsTerminalReceipt(t *testing.T) {
	r := newTestRuntime(t)
	deploy(t, r, deployment("spark", "game"))
	r.HoldNextInstall("game")
	lifecycleAction(t, r, model.ServerActionInstall, "interrupted", "")
	awaitInstallerOutput(t, r)
	r = reopenRuntime(t, r)

	before := lifecycleAction(t, r, model.ServerActionStatus, "", "")
	if before.Busy || before.OperationID != "interrupted" || before.State != model.RuntimeStateNotInstalled || before.OperationState != model.OperationInterrupted && before.OperationState != model.OperationFailed {
		t.Fatalf("unfinished installer survived restart: %+v", before)
	}

	replay := lifecycleAction(t, r, model.ServerActionInstall, "interrupted", "")
	if replay.Busy || replay.OperationState != before.OperationState || replay.ErrorCode != before.ErrorCode {
		t.Fatalf("replayed install lost terminal receipt: %+v", replay)
	}
}
