//go:build !production

package devspark

import (
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func TestUpgradePreservesPreinstallConsoleAndPendingInstallerAlert(t *testing.T) {
	ctx := t.Context()
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "spark")

	d := deployment("spark", "game")
	rule := model.LogAlert{Title: "Installer warning", Message: "Check console", Phase: model.LogInstallation, Severity: model.LogError, Any: []model.LogMatch{{Value: "warning"}}}
	d.Ember.LogAlerts = []model.LogAlert{rule}
	row := newRecord("spark", d)
	row.Logs = "Configuration received; ready to install.\n"
	detection := model.DetectedLogAlert{ID: strings.Repeat("a", 64), ExecutionID: strings.Repeat("b", 64), RuleKey: rule.Key(), Title: rule.Title, Message: rule.Message, Phase: rule.Phase, Severity: rule.Severity, DetectedAt: time.Now().Unix(), Line: "warning"}

	row.LogObservation = &model.LogObservation{Executions: map[model.LogPhase]string{model.LogInstallation: detection.ExecutionID}, Alerts: []model.DetectedLogAlert{detection}}
	if err := db.ORM().AutoMigrate(&row); err != nil {
		t.Fatal(err)
	}

	for _, item := range []any{&database.Ember{ID: d.Configuration.EmberID, Name: "Game", Definition: model.Ember{Schema: 1}}, &database.Server{ID: "game", SparkID: "spark", Name: "Game", EmberID: d.Configuration.EmberID, Variables: map[string]string{}, Ports: []model.ServerPort{}}, &row} {
		if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}

	issues := repository.NewLogAlertRepository(db.ORM())
	for pass := range 2 {
		host, err := Open(ctx, db.ORM(), Options{Directory: root, InstallInterval: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(host.Close)

		if got := lifecycleAction(t, host, model.ServerActionLogs, "", "").Logs; got != row.Logs {
			t.Fatalf("pre-install transcript on startup %d: %q", pass, got)
		}

		check := func(current bool) {
			t.Helper()

			obs := lifecycleAction(t, host, model.ServerActionStatus, "", "").LogObservation
			if obs == nil || obs.Executions[model.LogInstallation] == "" || (obs.Executions[model.LogInstallation] == detection.ExecutionID) != current {
				t.Fatalf("incorrect installer execution: %+v", obs)
			}

			if err := issues.Observe(ctx, "spark", "game", *obs, false); err != nil {
				t.Fatal(err)
			}

			got, err := issues.List(ctx, "game", true)
			if err != nil || current && (len(got) != 1 || got[0].ID != detection.ID) || !current && len(got) != 0 {
				t.Fatalf("incorrect active installer alerts: %+v, %v", got, err)
			}
		}
		check(true)

		if pass == 1 {
			lifecycleAction(t, host, model.ServerActionInstall, "install", "")
			awaitSuccess(t, host, "spark", "game")
			check(false)
		}

		host.Close()
	}
}

func TestUpgradePreservesCurrentObservations(t *testing.T) {
	for _, changeRule := range []bool{false, true} {
		name := "restart"
		if changeRule {
			name = "change-readiness-rule"
		}

		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			db, root := legacyDB(t)
			registerTestSparks(t, db.ORM(), "origin", "spark")

			d := deployment("spark", "game")
			d.Ember.Ready = "no longer in the console"
			rule := model.LogAlert{Title: "Warning", Message: "Check console", Phase: model.LogRuntime, Severity: model.LogError, Any: []model.LogMatch{{Value: "warning"}}}
			d.Ember.LogAlerts = []model.LogAlert{rule}
			r := newRecord("spark", d)
			r.State, r.StartedAt = model.RuntimeStateRunning, time.Now().Add(-time.Hour).Unix()
			current := model.DetectedLogAlert{ID: strings.Repeat("1", 64), ExecutionID: strings.Repeat("2", 64), RuleKey: rule.Key(), Title: rule.Title, Message: rule.Message, Phase: rule.Phase, Severity: rule.Severity, Line: "warning", DetectedAt: r.StartedAt}
			old := current
			old.ID, old.ExecutionID = strings.Repeat("3", 64), strings.Repeat("4", 64)

			r.LogObservation = &model.LogObservation{Executions: map[model.LogPhase]string{model.LogRuntime: current.ExecutionID}, Alerts: []model.DetectedLogAlert{old, current}}
			if err := db.ORM().AutoMigrate(&r); err != nil {
				t.Fatal(err)
			}

			for _, row := range []any{&database.Ember{ID: d.Configuration.EmberID, Name: "Game", Definition: model.Ember{Schema: 1}}, &database.Server{ID: "game", SparkID: "origin", Name: "Game", EmberID: d.Configuration.EmberID, Variables: map[string]string{}, Ports: []model.ServerPort{}}, &r} {
				if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}

			issues := repository.NewLogAlertRepository(db.ORM())
			if err := issues.Observe(ctx, "origin", "game", *r.LogObservation, false); err != nil {
				t.Fatal(err)
			}

			if err := db.ORM().Model(&database.Server{}).Where("id = ?", "game").Update("spark_id", "spark").Error; err != nil {
				t.Fatal(err)
			}

			host, err := Open(ctx, db.ORM(), Options{Directory: root})
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()

			poll := func(wantReady bool) *model.LogObservation {
				t.Helper()

				s := lifecycleAction(t, host, model.ServerActionStatus, "", "")
				if s.State != model.RuntimeStateRunning || s.Ready != wantReady || s.LogObservation == nil {
					t.Fatalf("upgraded status (want ready %t): %+v", wantReady, s)
				}

				if err := issues.Observe(ctx, "spark", "game", *s.LogObservation, false); err != nil {
					t.Fatal(err)
				}

				return s.LogObservation
			}
			obs := poll(true)

			execution := obs.Executions[model.LogRuntime]
			if len(obs.Alerts) != 2 || obs.Alerts[0].ExecutionID != old.ExecutionID || obs.Alerts[0].ID != old.ID || obs.Alerts[1].ExecutionID != execution || obs.Alerts[1].ID != current.ID || execution == current.ExecutionID {
				t.Fatalf("incorrect runtime history: %+v", obs)
			}

			active, err := issues.List(ctx, "game", true)
			if err != nil || len(active) != 1 || active[0].ID != current.ID || active[0].ExecutionID != execution || active[0].Line != current.Line {
				t.Fatalf("incorrect active panel issues: %+v, %v", active, err)
			}

			if changeRule {
				d.Ember.Ready = "different readiness marker"
				deploy(t, host, d)

				if poll(false).Executions[model.LogRuntime] != execution {
					t.Fatal("readiness rule change unexpectedly replaced execution")
				}

				return
			}

			lifecycleAction(t, host, model.ServerActionRestart, "restart", "")
			awaitSuccess(t, host, "spark", "game")

			if poll(false).Executions[model.LogRuntime] == execution {
				t.Fatal("restart retained imported execution")
			}

			if active, err := issues.List(ctx, "game", true); err != nil || len(active) != 0 {
				t.Fatalf("stale issue remained active after restart: %+v, %v", active, err)
			}
		})
	}
}
