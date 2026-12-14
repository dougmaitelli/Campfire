//go:build !production

package devspark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func TestLegacyInstallerConsoleWithoutPhase(t *testing.T) {
	for _, op := range []model.ServerAction{model.ServerActionInstall, model.ServerActionReinstall, model.ServerActionUpdate} {
		t.Run(string(op), func(t *testing.T) {
			r := newRecord("spark", deployment("spark", "game"))
			r.Operation, r.State, r.Logs = op, model.RuntimeStateStopped, "installer transcript\n"

			host := openRecoveryRecord(t, r)
			if s := lifecycleAction(t, host, model.ServerActionStatus, "", ""); !s.ContainerAbsent || s.State != model.RuntimeStateStopped {
				t.Fatalf("legacy installation acquired an empty game container: %+v", s)
			}

			assertConsoleContains(t, host, "spark", "game", r.Logs)
		})
	}
}

func TestMigrationPreservesImportedStoppedMoveConsole(t *testing.T) {
	for _, tc := range []struct {
		name   string
		state  model.JobState
		resume bool
		commit bool
	}{
		{"before_prepare_activate", model.JobStateAbsent, true, true},
		{"before_prepare_cancel", model.JobStateAbsent, false, false},
		{"imported_activate", model.JobStateImported, false, true},
		{"imported_cancel", model.JobStateImported, false, false},
		{"receiving_activate", model.JobStateReceiving, true, true},
		{"receiving_cancel", model.JobStateReceiving, false, false},
		{"resumed_import_cancel", model.JobStateReceiving, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "source", "target")

			source := newRecord("source", deployment("source", "world"))
			rule := model.LogAlert{Title: "World warning", Message: "Review console", Phase: model.LogRuntime, Severity: model.LogError, Any: []model.LogMatch{{Value: "world warning"}}}
			source.Deployment.Ember.LogAlerts = []model.LogAlert{rule}
			source.State, source.Operation = model.RuntimeStateStopped, model.ServerActionStop
			source.StartedAt = time.Date(2024, 10, 27, 3, 33, 0, 0, time.UTC).Unix()
			source.Logs = "2024-10-27T03:33:19Z world warning\n2024-10-27T03:33:20Z World flushed and stopped\n"
			source.LogCursor = len(source.Logs)
			warning := model.DetectedLogAlert{ID: strings.Repeat("a", 64), ExecutionID: strings.Repeat("b", 64), RuleKey: rule.Key(), Title: rule.Title, Message: rule.Message, Severity: rule.Severity, Phase: rule.Phase, DetectedAt: source.StartedAt + 19, Line: "world warning"}
			source.LogObservation = &model.LogObservation{Executions: map[model.LogPhase]string{model.LogRuntime: warning.ExecutionID}, Alerts: []model.DetectedLogAlert{warning}}

			target := source.Deployment
			target.Configuration.SparkID = "target"

			payload, err := json.Marshal(transferPayload{ID: "move", Runtime: source})
			if err != nil {
				t.Fatal(err)
			}

			receipt := payload
			if tc.state == model.JobStateReceiving {
				receipt = payload[:10]
			}

			frozenLogs := source.Logs

			const sourceOnly = "output after the snapshot"

			source.Logs += "2024-10-27T03:33:21Z " + sourceOnly + "\n"
			hash := sha256.Sum256(payload)
			digest := hex.EncodeToString(hash[:])
			peers := []transferRecord{{ID: "move", SparkID: "source", ServerID: "world", State: model.JobStateReady, Size: int64(len(payload)), Digest: digest, Data: payload}}

			if tc.state == model.JobStateAbsent {
				receipt = nil

				job := database.ServerJob{ID: "move", Type: model.JobTransfer, SourceServerID: "world", TargetServerID: "world", SourceSparkID: "source", TargetSparkID: "target", Status: model.JobRunning, Step: model.JobExporting}
				if err := db.ORM().Create(&job).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				peers = append(peers, transferRecord{ID: "move", SparkID: "target", ServerID: "world", State: tc.state, Size: int64(len(payload)), Digest: digest, Data: receipt})
			}

			insertLegacyRows(t, db, &source, &transferDeployment{ServerID: target.ServerID, SparkID: "target", Deployment: target}, &peers)

			server := database.Server{ID: source.ServerID, SparkID: "source", Name: "World", EmberID: target.Configuration.EmberID, Variables: map[string]string{}, Ports: []model.ServerPort{}}
			for _, row := range []any{&database.Ember{ID: server.EmberID, Name: "Game", Definition: model.Ember{Schema: 1}}, &server} {
				if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}

			issues := repository.NewLogAlertRepository(db.ORM())
			if err := issues.Observe(ctx, "source", server.ID, *source.LogObservation, false); err != nil {
				t.Fatal(err)
			}

			r, err := Open(ctx, db.ORM(), Options{Directory: root})
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(r.Close)

			checkFrozen := func(spark string) string {
				t.Helper()

				s := action(t, r, spark, model.RuntimeRequest{ServerID: server.ID, Action: model.ServerActionStatus})
				if s.State != model.RuntimeStateStopped || s.Ready || s.LogObservation == nil {
					t.Fatalf("%s did not retain the stopped game: %+v", spark, s)
				}

				obs := s.LogObservation

				id := obs.Executions[model.LogRuntime]
				if id == "" || len(obs.Alerts) != 1 || obs.Alerts[0].ID != warning.ID || obs.Alerts[0].ExecutionID != id {
					t.Fatalf("%s lost the current occurrence: %+v", spark, obs)
				}

				if err := issues.Observe(ctx, spark, server.ID, *obs, false); err != nil {
					t.Fatal(err)
				}

				active, err := issues.List(ctx, server.ID, true)
				if err != nil || len(active) != 1 || active[0].ID != warning.ID || active[0].ExecutionID != id || active[0].Line != warning.Line {
					t.Fatalf("active issues on %s: %+v, %v", spark, active, err)
				}

				want := source.Logs
				if spark == "target" {
					want = frozenLogs

					snapshot := action(t, r, spark, model.RuntimeRequest{ServerID: server.ID, Action: model.ServerActionLogs})
					if strings.Contains(snapshot.Logs, sourceOnly) {
						t.Fatal("destination used live source output instead of the frozen export")
					}
				}

				assertConsoleContains(t, r, spark, server.ID, want)

				return id
			}
			checkEmpty := func(spark string) {
				t.Helper()

				status := action(t, r, spark, model.RuntimeRequest{ServerID: server.ID, Action: model.ServerActionStatus})
				if obs := status.LogObservation; obs != nil && (len(obs.Executions) != 0 || len(obs.Alerts) != 0) {
					t.Fatalf("%s inherited a frozen execution: %+v", spark, obs)
				}

				snapshot := action(t, r, spark, model.RuntimeRequest{ServerID: server.ID, Action: model.ServerActionLogs})
				if strings.Contains(snapshot.Logs, "world warning") {
					t.Fatalf("%s inherited frozen output: %q", spark, snapshot.Logs)
				}
			}
			frozen := checkFrozen("source")
			move := transferTestJob{t: t, runtime: r, id: "move", server: server.ID}

			if tc.state != model.JobStateImported {
				checkEmpty("target")

				r = reopenRuntime(t, r)
				move.runtime = r
			}

			if tc.state == model.JobStateAbsent {
				if got := move.call("target", model.JobRequest{Operation: model.JobOperationStatus}); got.State != model.JobStateAbsent {
					t.Fatalf("migration prepared the destination: %+v", got)
				}

				if tc.resume {
					archive := move.call("source", model.JobRequest{Operation: model.JobOperationExport})
					move.call("target", model.JobRequest{Operation: model.JobOperationPrepare, Size: archive.Size, Digest: archive.Digest})
				}
			}

			if tc.resume {
				p := move.call("target", model.JobRequest{Operation: model.JobOperationStatus})

				chunk := move.call("source", model.JobRequest{Operation: model.JobOperationRead, Offset: p.Offset})
				if p.Offset != int64(len(receipt)) || int64(len(chunk.Data))+p.Offset != p.Size {
					t.Fatalf("cannot resume partial receipt: offset %d, remaining %d, size %d", p.Offset, len(chunk.Data), p.Size)
				}

				move.call("target", model.JobRequest{Operation: model.JobOperationWrite, Offset: p.Offset, Data: chunk.Data})

				if got := move.call("target", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateImported {
					t.Fatal(got)
				}
				// The panel still owns the source placement; no cutover yet.
				assertConsoleContains(t, r, "target", server.ID, frozenLogs)
				r = reopenRuntime(t, r)
				move.runtime = r
			}

			spark := "source"
			if tc.commit {
				spark = "target"
				if got := move.call(spark, model.JobRequest{Operation: model.JobOperationActivate}); got.State != model.JobStateActive {
					t.Fatal(got)
				}

				if err := db.ORM().Model(&server).Update("spark_id", spark).Error; err != nil {
					t.Fatal(err)
				}

				if got := move.call("source", model.JobRequest{Operation: model.JobOperationCleanup}); got.State != model.JobStateRetired {
					t.Fatal(got)
				}
			} else {
				// Cancelling during export releases only the source.
				if tc.state != model.JobStateAbsent {
					if got := move.call("target", model.JobRequest{Operation: model.JobOperationDiscard}); got.State != model.JobStateDiscarded {
						t.Fatal(got)
					}
				}

				if got := move.call("source", model.JobRequest{Operation: model.JobOperationRelease}); got.State != model.JobStateReleased {
					t.Fatal(got)
				}
			}

			r = reopenRuntime(t, r)
			if _, err := os.Stat(frozenHistoryPath(filepath.Join(root, "nodes"), server.ID, move.id)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("finished move retained its private history receipt: %v", err)
			}

			if got := checkFrozen(spark); got != frozen {
				t.Fatalf("frozen game execution changed from %s to %s", frozen, got)
			}

			if tc.commit {
				checkEmpty("source")
			} else {
				checkEmpty("target")
				// A subsequent ordinary move carries only data and backups. It
				// cannot revive the cancelled move's host-local checkpoint.
				reuse := transferTestJob{t: t, runtime: r, id: "next-move", server: server.ID}
				reuse.upload("source", "target")

				if got := reuse.call("target", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateImported {
					t.Fatal(got)
				}

				checkEmpty("target")
				reuse.call("target", model.JobRequest{Operation: model.JobOperationDiscard})
				reuse.call("source", model.JobRequest{Operation: model.JobOperationRelease})
			}

			action(t, r, spark, model.RuntimeRequest{ServerID: server.ID, Action: model.ServerActionStart, OperationID: "new-start"})

			obs := awaitSuccess(t, r, spark, server.ID).LogObservation
			if obs == nil || obs.Executions[model.LogRuntime] == "" || obs.Executions[model.LogRuntime] == frozen {
				t.Fatalf("new run did not get its own execution: %+v", obs)
			}

			if err := issues.Observe(ctx, spark, server.ID, *obs, false); err != nil {
				t.Fatal(err)
			}

			if active, err := issues.List(ctx, server.ID, true); err != nil || len(active) != 0 {
				t.Fatalf("new run inherited old issues: %+v, %v", active, err)
			}
		})
	}
}

func TestUpgradePreservesDismissedAlertAndDetectsUnreadOutput(t *testing.T) {
	for _, schema := range []string{"with-cursor", "missing-cursor"} {
		t.Run(schema, func(t *testing.T) {
			ctx := t.Context()
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "spark")

			d := deployment("spark", "game")
			for _, text := range []string{"dismissed warning", "unread warning", "scanned warning", "live warning"} {
				d.Ember.LogAlerts = append(d.Ember.LogAlerts, model.LogAlert{Title: text, Message: "Review console", Severity: model.LogError, Phase: model.LogRuntime, Any: []model.LogMatch{{Value: text}}})
			}

			r := newRecord("spark", d)
			r.State = model.RuntimeStateRunning
			r.Files = fileTree{"world.dat": "save"}
			r.StartedAt = 1700000000
			stamp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano) + " " // also exercise live output earlier than imported timestamps
			r.Logs = stamp + "dismissed warning\n" + stamp + "scanned warning\n"
			r.LogCursor = len(r.Logs)
			r.Logs += stamp + "unread warning\n"
			legacyID, execution := strings.Repeat("a", 64), strings.Repeat("b", 64)
			rule := d.Ember.LogAlerts[0]

			r.LogObservation = &model.LogObservation{Executions: map[model.LogPhase]string{model.LogRuntime: execution}, Alerts: []model.DetectedLogAlert{{ID: legacyID, RuleKey: rule.Key(), ExecutionID: execution, Phase: model.LogRuntime, Title: rule.Title, Message: rule.Message, Severity: rule.Severity, DetectedAt: r.StartedAt, Line: rule.Title}}}
			if err := db.ORM().AutoMigrate(&r); err != nil {
				t.Fatal(err)
			}

			for _, row := range []any{&database.Ember{ID: d.Configuration.EmberID, Name: "Game", Definition: model.Ember{Schema: 1}}, &database.Server{ID: "game", Name: "Game", SparkID: "spark", EmberID: d.Configuration.EmberID, Variables: map[string]string{}, Ports: []model.ServerPort{}}, &r} {
				if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}

			if schema == "missing-cursor" {
				if err := db.ORM().Migrator().DropColumn(&r, "LogCursor"); err != nil {
					t.Fatal(err)
				}
			}

			store := repository.NewLogAlertRepository(db.ORM())
			if err := store.Observe(ctx, "spark", "game", *r.LogObservation, false); err != nil {
				t.Fatal(err)
			}

			if err := store.Dismiss(ctx, "game", legacyID); err != nil {
				t.Fatal(err)
			}

			host, err := Open(ctx, db.ORM(), Options{Directory: root})
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()

			observe := func(title string) *model.LogObservation {
				t.Helper()

				deadline, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()

				for {
					s := lifecycleAction(t, host, model.ServerActionStatus, "", "")
					if s.LogObservation != nil {
						for _, a := range s.LogObservation.Alerts {
							if a.Title == title && a.ID != legacyID {
								return s.LogObservation
							}
						}
					}

					select {
					case <-deadline.Done():
						t.Fatalf("missing %q: %+v", title, s.LogObservation)
					case <-time.After(time.Millisecond):
					}
				}
			}
			obs := observe("unread warning")

			want := 2
			if schema == "missing-cursor" {
				want++
			}

			if len(obs.Alerts) != want || obs.Alerts[0].ID != legacyID {
				t.Fatalf("replayed or lost historical detections: %+v", obs)
			}

			if err := store.Observe(ctx, "spark", "game", *obs, false); err != nil {
				t.Fatal(err)
			}

			active, err := store.List(ctx, "game", true)
			if err != nil || len(active) != want-1 {
				t.Fatalf("dismissal did not survive upgrade: %+v, %v", active, err)
			}

			var count int64
			if err := db.ORM().Model(&database.Notification{}).Count(&count).Error; err != nil || count != int64(want) {
				t.Fatalf("notifications after replay: %d, %v", count, err)
			}

			lifecycleAction(t, host, model.ServerActionCommand, "", "dismissed warning and live warning")

			obs = observe("live warning")

			want++
			if len(obs.Alerts) != want {
				t.Fatalf("dismissed rule fired again during the imported execution: %+v", obs)
			}

			lifecycleAction(t, host, model.ServerActionRestart, "restart", "")
			awaitSuccess(t, host, "spark", "game")
			lifecycleAction(t, host, model.ServerActionCommand, "", "dismissed warning")

			obs = observe("dismissed warning")
			if len(obs.Alerts) != want+1 {
				t.Fatalf("new output did not produce a distinct occurrence: %+v", obs)
			}
		})
	}
}
