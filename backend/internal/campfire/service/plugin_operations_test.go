package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"
)

func fixtureActivity(t *testing.T, s *PluginService) *ActivityService {
	t.Helper()

	activity, ok := s.lifecycle.Activity.(*ActivityService)
	if !ok || activity == nil {
		t.Fatal("plugin fixture requires the activity service")
	}

	return activity
}

func pluginOperationFixture(t *testing.T, action model.ServerAction) (*PluginService, *database.Database, *activityRuntime, plugins.View, Principal) {
	t.Helper()

	activity, db, runtime, owner := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), activity.lifecycle)
	ctx := t.Context()
	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.operations", Name: "Operations", Version: "1.0.0",
		Permissions: []string{plugins.ServerActionPermission(action)}, Actions: []plugins.Action{{ID: "run", Name: "Run", Triggers: []plugins.ActionMode{plugins.ActionManual}}}}
	// handle() calls the named import with no arguments.
	name := "server_" + string(action)
	module := []byte("\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f")
	module = append(module, 2, byte(13+len(name)), 1, 8)
	module = append(module, "campfire"...)
	module = append(module, byte(len(name)))
	module = append(module, name...)
	module = append(module, "\x00\x00\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x01\x0a\x06\x01\x04\x00\x10\x00\x0b"...)

	pkg, err := s.Install(ctx, pluginModuleBundle(t, m, module))
	if err != nil {
		t.Fatal(err)
	}

	configured, err := s.Configure(ctx, m.ID, pkg.Revision, plugins.Config{Digest: pkg.Digest, ServerIDs: []string{"game"}})
	if err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: pkg.Digest, Permissions: m.Permissions}
	if _, err := s.Enable(WithActor(ctx, owner), m.ID, configured.Revision, approval); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("non-administrator approved plugin operations", err)
	}

	admin, err := activity.principal(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}

	enabled, err := s.Enable(WithActor(ctx, admin), m.ID, configured.Revision, approval)
	if err != nil {
		t.Fatal(err)
	}

	return s, db, runtime, enabled, admin
}

func invokePluginOperation(t *testing.T, s *PluginService, actor Principal, item plugins.View) database.ScheduleRun {
	t.Helper()

	ctx := t.Context()
	if _, err := s.RunAction(ctx, actor, item.Manifest.ID, item.Revision, "game", "run"); err != nil {
		t.Fatal(err)
	}

	if ok, err := s.deliverPlugin(ctx); !ok || err != nil {
		t.Fatal("plugin delivery", ok, err)
	}

	pending, err := fixtureActivity(t, s).Store.Pending(ctx)
	if err != nil || len(pending) != 1 || pending[0].State != execution.Queued || pending[0].PluginID != item.Manifest.ID || pending[0].UserID != actor.UserID {
		t.Fatal("expected one attributed operation", pending, err)
	}

	return pending[0]
}

func processQueued(ctx context.Context, activity *ActivityService, run database.ScheduleRun) error {
	if !activity.reserve(run.ServerID, true) {
		return errors.New("queued operation is already reserved")
	}
	defer activity.release(run.ServerID)

	return activity.process(ctx, run)
}

type blockedOfflineSpark chan struct{}

func (gate blockedOfflineSpark) Connected(id string) bool {
	if id != "offline" {
		return true
	}

	<-gate

	return false
}

func TestOfflinePluginOperationsLeaveRoomForDueSchedules(t *testing.T) {
	s, db, runtime, item, admin := pluginOperationFixture(t, model.ServerActionRestart)
	ctx, activity := t.Context(), fixtureActivity(t, s)
	due := savedSchedule(t, activity, admin, model.ServerActionCommand)

	if err := db.ORM().Create(&database.Spark{ID: "offline", Name: "Offline", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}).Error; err != nil {
		t.Fatal(err)
	}

	var server database.Server
	if err := db.ORM().Take(&server, "id = ?", "game").Error; err != nil {
		t.Fatal(err)
	}

	servers := make([]string, activityWorkers)
	for i := range servers {
		servers[i] = fmt.Sprintf("offline-%d", i)
		server.ID, server.Name, server.SparkID = servers[i], servers[i], "offline"

		if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(&server).Error; err != nil {
			t.Fatal(err)
		}
	}

	configured, err := s.Configure(ctx, item.Manifest.ID, item.Revision, plugins.Config{Digest: item.Digest, ServerIDs: servers})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range servers {
		if _, err := s.RunAction(ctx, admin, item.Manifest.ID, configured.Revision, id, "run"); err != nil {
			t.Fatal(err)
		}

		if ok, err := s.deliverPlugin(ctx); !ok || err != nil {
			t.Fatal("plugin delivery", ok, err)
		}
	}

	queued, err := activity.Store.Pending(ctx)
	if err != nil || len(queued) != len(servers) {
		t.Fatal("expected one operation per offline server", queued, err)
	}

	// Hold all connectivity checks until the same scheduler pass has
	// considered the online schedule. No timer or goroutine ordering needed.
	gate := make(blockedOfflineSpark)
	s.lifecycle.Sparks.connectivity = gate

	for _, run := range queued {
		activity.dispatchPending(ctx, run)
	}

	activity.dispatchDue(ctx, due)
	close(gate)
	activity.wg.Wait()

	runs, err := activity.ExecutionPage(ctx, admin, due.ServerID, due.ID, pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || len(runs.Items) != 1 || runs.Items[0].State != execution.Succeeded || runtime.calls != 1 {
		t.Fatal("offline checks prevented online dispatch", runs, runtime.calls, err)
	}

	waiting, err := activity.Store.Pending(ctx)
	if err != nil || len(waiting) != len(servers) {
		t.Fatal("lost offline operations", waiting, err)
	}

	for _, run := range waiting {
		if run.State != execution.Queued || run.StartedAt != 0 || run.PolledAt == 0 {
			t.Fatal("offline operation was claimed or not rotated", run)
		}
	}
}

func TestPluginOperationWaitsForDispatchCapacity(t *testing.T) {
	s, _, runtime, item, admin := pluginOperationFixture(t, model.ServerActionRestart)
	ctx, activity := t.Context(), fixtureActivity(t, s)
	run := invokePluginOperation(t, s, admin, item)

	for i := range activityWorkers {
		if !activity.reserve(fmt.Sprint(i), false) {
			t.Fatal("could not fill dispatch pool")
		}
	}

	if err := processQueued(ctx, activity, run); err != nil {
		t.Fatal(err)
	}

	waiting, err := activity.Store.Run(ctx, run.ID)
	if err != nil || waiting.State != execution.Queued || waiting.StartedAt != 0 || waiting.PolledAt == 0 || runtime.calls != 0 {
		t.Fatal("operation claimed without a free slot", waiting, runtime.calls, err)
	}

	activity.release("0")

	if err := processQueued(ctx, activity, waiting); err != nil || runtime.calls != 1 || runtime.lastRequest.OperationID != run.ID {
		t.Fatal("operation did not dispatch after a slot opened", err, runtime.calls)
	}
}

func TestPluginOperationDispatchAndAudit(t *testing.T) {
	for _, action := range []model.ServerAction{
		model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup,
	} {
		t.Run(string(action), func(t *testing.T) {
			s, db, runtime, item, admin := pluginOperationFixture(t, action)
			ctx, activity := t.Context(), fixtureActivity(t, s)
			run := invokePluginOperation(t, s, admin, item)

			if again := invokePluginOperation(t, s, admin, item); again.ID != run.ID || runtime.calls != 0 {
				t.Fatal("duplicate or synchronous dispatch", again)
			}

			history, err := s.Activity(ctx, item.Manifest.ID, pagination.Request{Page: 1, Size: 10})
			if err != nil || len(history.Items) != 2 ||
				history.Items[0].ServerActionOutcome != plugins.ActionCooldown || history.Items[0].OperationID != "" ||
				history.Items[1].ServerActionOutcome != plugins.ActionAccepted || history.Items[1].OperationID != run.ID || history.Items[1].ServerAction != action {
				t.Fatal("admission not reflected in activity", history, err)
			}

			// A restart before dispatch leaves the queue intact. Two polls can
			// observe it, but only the first claim may call Spark.
			if err := activity.Store.Recover(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}

			for range 2 {
				if err := processQueued(ctx, activity, run); err != nil {
					t.Fatal(err)
				}
			}

			got := runtime.lastRequest
			if runtime.calls != 1 || got.ServerID != "game" || got.OperationID != run.ID || got.Action != action || got.BackupOptions.StopServer || (action == model.ServerActionBackup && got.BackupOptions.Mode != model.BackupModeFull) {
				t.Fatal("unexpected operation", got, runtime.calls)
			}

			if err := activity.Store.Recover(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}

			finished, err := activity.Store.Run(ctx, run.ID)
			if err != nil || finished.State != execution.Interrupted || RetryableExecution(finished) {
				t.Fatal("dispatch was replayable after restart", finished, err)
			}

			if _, err := activity.Retry(ctx, admin, run.ID); !errors.Is(err, repository.ErrAccessInput) {
				t.Fatal("manual replay permitted", err)
			}

			var audit database.AuditEvent
			if err := db.ORM().Where("operation_id = ?", run.ID).Take(&audit).Error; err != nil ||
				audit.Target != "server:game" || audit.PluginID != item.Manifest.ID ||
				audit.UserID == nil || *audit.UserID != admin.UserID || audit.Outcome != "interrupted" {
				t.Fatal("missing operation attribution", audit, err)
			}
		})
	}
}

func TestDelegatedPluginOperationPermissions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		action  model.ServerAction
		native  model.PermissionID
		allowed bool
	}{
		{"run alone cannot force stop", model.ServerActionKill, "", false},
		{"operate cannot back up", model.ServerActionBackup, accessperm.ServerOperate, false},
		{"operate allows restart", model.ServerActionRestart, accessperm.ServerOperate, true},
		{"backup grant allows backup", model.ServerActionBackup, accessperm.ServerBackupsCreate, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, runtime, item, admin := pluginOperationFixture(t, tc.action)
			ctx, activity := t.Context(), fixtureActivity(t, s)
			access := activity.auth.Access()

			caller, err := activity.principal(ctx, 4)
			if err != nil {
				t.Fatal(err)
			}

			role, err := access.SaveRole(ctx, 0, "Plugin runners", model.RoleScopeServer, []model.PermissionID{accessperm.ServerPluginsRun})
			if err != nil {
				t.Fatal(err)
			}

			if _, err := access.GrantServer(ctx, admin, "game", AccessGrantInput{RoleID: &caller.RoleID, AccessRoleID: role.ID}); err != nil {
				t.Fatal(err)
			}

			// Combine the platform-role grant with an independent direct grant.
			if tc.native != "" {
				native, err := access.SaveRole(ctx, 0, "Native", model.RoleScopeServer, []model.PermissionID{tc.native})
				if err != nil {
					t.Fatal(err)
				}

				if _, err := access.GrantServer(ctx, admin, "game", AccessGrantInput{Username: caller.Username, AccessRoleID: native.ID}); err != nil {
					t.Fatal(err)
				}
			}

			if !tc.allowed {
				if _, err := s.RunAction(ctx, caller, item.Manifest.ID, item.Revision, "game", "run"); err != nil {
					t.Fatal(err)
				}

				if ok, err := s.deliverPlugin(ctx); !ok || err != nil {
					t.Fatal("plugin delivery", ok, err)
				}

				page, err := s.Activity(ctx, item.Manifest.ID, pagination.Request{Page: 1, Size: 1})
				if err != nil || len(page.Items) != 1 || page.Items[0].ServerActionOutcome != plugins.ActionDenied || page.Items[0].OperationID != "" {
					t.Fatal("manual action borrowed approver permission", page, err)
				}

				if pending, err := activity.Store.Pending(ctx); err != nil || len(pending) != 0 || runtime.calls != 0 {
					t.Fatal("denied request reached the operation queue", pending, err)
				}

				return
			}

			run := invokePluginOperation(t, s, caller, item)
			if err := processQueued(ctx, activity, run); err != nil || runtime.calls != 1 || runtime.lastRequest.Action != tc.action {
				t.Fatal("delegated operation not dispatched", runtime.lastRequest, err)
			}

			if err := activity.Store.Recover(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}

			var audit database.AuditEvent
			if err := db.ORM().Where("operation_id = ?", run.ID).Take(&audit).Error; err != nil || audit.UserID == nil ||
				*audit.UserID != caller.UserID || audit.Username != caller.Username || audit.PluginID != item.Manifest.ID {
				t.Fatal("delegated operation did not retain its caller", audit, err)
			}
		})
	}
}

func TestDelegatedPluginOperationRechecksBothGrants(t *testing.T) {
	for _, revoke := range []model.PermissionID{accessperm.ServerPluginsRun, accessperm.ServerOperate} {
		t.Run(string(revoke), func(t *testing.T) {
			s, _, runtime, item, admin := pluginOperationFixture(t, model.ServerActionRestart)
			ctx, activity := t.Context(), fixtureActivity(t, s)
			access := activity.auth.Access()

			caller, err := activity.principal(ctx, 4)
			if err != nil {
				t.Fatal(err)
			}

			role, err := access.SaveRole(ctx, 0, "Runner", model.RoleScopeServer, []model.PermissionID{accessperm.ServerPluginsRun, accessperm.ServerOperate})
			if err != nil {
				t.Fatal(err)
			}

			if _, err := access.GrantServer(ctx, admin, "game", AccessGrantInput{Username: caller.Username, AccessRoleID: role.ID}); err != nil {
				t.Fatal(err)
			}

			run := invokePluginOperation(t, s, caller, item)

			s.lifecycle.actions = &afterStatusRuntime{activityRuntime: runtime, afterStatus: func() {
				keep := accessperm.ServerOperate
				if revoke == accessperm.ServerOperate {
					keep = accessperm.ServerPluginsRun
				}

				if _, err := access.SaveRole(ctx, role.ID, role.Name, role.Scope, []model.PermissionID{model.PermissionID(keep)}); err != nil {
					t.Fatal(err)
				}

				// The final database check must stand on its own if the role
				// changed just after the native permission was read.
				if err := activity.Store.CheckPluginOperation(ctx, run); !errors.Is(err, repository.ErrAccessDenied) {
					t.Fatal("operation authorized with only one grant", keep, err)
				}
			}}

			if err := processQueued(ctx, activity, run); err != nil {
				t.Fatal(err)
			}

			final, err := activity.Store.Run(ctx, run.ID)
			if err != nil || final.State != execution.Failed || runtime.calls != 0 {
				t.Fatal("revoked grant survived the final permission check", final, runtime.calls, err)
			}
		})
	}
}

func TestPluginOperationRevokedDuringStatus(t *testing.T) {
	for _, change := range []string{"disable", "revoke server", "demote approver"} {
		t.Run(change, func(t *testing.T) {
			s, db, runtime, item, admin := pluginOperationFixture(t, model.ServerActionStart)
			ctx := t.Context()
			run := invokePluginOperation(t, s, admin, item)
			checked := false

			s.lifecycle.actions = &afterStatusRuntime{activityRuntime: runtime, afterStatus: func() {
				checked = true

				var err error

				switch change {
				case "disable":
					_, err = s.Disable(ctx, item.Manifest.ID, item.Revision)
				case "revoke server":
					_, err = s.Configure(ctx, item.Manifest.ID, item.Revision, plugins.Config{Digest: item.Digest})
				case "demote approver":
					err = db.ORM().Model(&database.User{}).Where("id = ?", admin.UserID).Update("role_id", database.UserRole).Error
				}

				if err != nil {
					t.Fatal(err)
				}
			}}

			if err := processQueued(ctx, fixtureActivity(t, s), run); err != nil {
				t.Fatal(err)
			}

			saved, err := fixtureActivity(t, s).Store.Run(ctx, run.ID)
			if err != nil || !checked || runtime.calls != 0 || saved.State != execution.Failed {
				t.Fatal("revocation during status was ignored", checked, runtime.calls, saved, err)
			}
		})
	}
}

func TestPluginOperationWaitsForSpark(t *testing.T) {
	for _, outcome := range []string{"reconnect", "expire"} {
		t.Run(outcome, func(t *testing.T) {
			s, db, runtime, item, admin := pluginOperationFixture(t, model.ServerActionRestart)
			ctx, activity := t.Context(), fixtureActivity(t, s)
			run := invokePluginOperation(t, s, admin, item)
			connection := &activityConnectivity{}
			s.lifecycle.Sparks.connectivity = connection

			if err := activity.Store.Recover(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}

			if err := processQueued(ctx, activity, run); err != nil {
				t.Fatal(err)
			}

			waiting, err := activity.Store.Pending(ctx)
			if err != nil || len(waiting) != 1 || waiting[0].State != execution.Queued || waiting[0].StartedAt != 0 || waiting[0].PolledAt == 0 || runtime.calls != 0 {
				t.Fatal("offline operation was not rotated in the queue", waiting, runtime.calls, err)
			}

			if outcome == "expire" {
				if err := db.ORM().Model(&run).Update("created_at", 1).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				connection.online.Store(true)
			}

			pending, err := activity.Store.Pending(ctx)
			if err != nil || len(pending) != 1 {
				t.Fatal(pending, err)
			}

			if err := processQueued(ctx, activity, pending[0]); err != nil {
				t.Fatal(err)
			}

			final, err := activity.Store.Run(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}

			if outcome == "expire" {
				if final.State != execution.Failed || runtime.calls != 0 || final.Message != "Plugin operation expired before dispatch." {
					t.Fatal("expired operation was not rejected", final, runtime.calls)
				}
			} else if final.State != execution.Running || runtime.calls != 1 || runtime.lastRequest.OperationID != run.ID {
				t.Fatal("operation did not resume on reconnect", final, runtime.calls)
			}
		})
	}
}

type disconnectRuntime struct {
	*activityRuntime
	connection *activityConnectivity
	phase      string
}

func (d *disconnectRuntime) Action(ctx context.Context, node string, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	if request.Action == model.ServerActionStatus {
		switch d.phase {
		case "during status":
			return model.RuntimeStatus{}, agents.ErrDisconnected
		case "after status":
			d.connection.online.Store(false)
		}
	} else {
		if d.phase == "before send" {
			return model.RuntimeStatus{}, agents.ErrDisconnectedBeforeSend
		}

		if d.phase == "after send" {
			_, _ = d.activityRuntime.Action(ctx, node, request)
			return model.RuntimeStatus{}, agents.ErrDisconnected
		}
	}

	return d.activityRuntime.Action(ctx, node, request)
}

func TestPluginOperationDisconnectBoundary(t *testing.T) {
	for _, phase := range []string{"during status", "after status", "before send", "after send"} {
		t.Run(phase, func(t *testing.T) {
			s, _, runtime, item, admin := pluginOperationFixture(t, model.ServerActionRestart)
			ctx, activity := t.Context(), fixtureActivity(t, s)
			run := invokePluginOperation(t, s, admin, item)
			connection := &activityConnectivity{}
			connection.online.Store(true)
			s.lifecycle.Sparks.connectivity = connection
			s.lifecycle.actions = &disconnectRuntime{activityRuntime: runtime, connection: connection, phase: phase}

			if err := processQueued(ctx, activity, run); err != nil {
				t.Fatal(err)
			}

			s.lifecycle.actions = runtime

			connection.online.Store(true)

			if err := activity.Store.Recover(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}

			saved, err := activity.Store.Run(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}

			if phase == "after send" {
				if saved.State != execution.Interrupted || runtime.calls != 1 || RetryableExecution(saved) {
					t.Fatal("lost acknowledgement became replayable", saved, runtime.calls)
				}

				return
			}

			if saved.State != execution.Queued || saved.StartedAt != 0 || saved.CreatedAt != run.CreatedAt || runtime.calls != 0 {
				t.Fatal("unsent operation lost its queue position or expiry", saved, runtime.calls)
			}

			if err := processQueued(ctx, activity, saved); err != nil || runtime.calls != 1 || runtime.lastRequest.OperationID != run.ID {
				t.Fatal("reconnected operation was not sent exactly once", err, runtime.calls)
			}
		})
	}
}

func TestPluginOperationRechecksApprovalBeforeDispatch(t *testing.T) {
	for _, change := range []string{"disable and re-enable", "demote approver", "expire"} {
		t.Run(change, func(t *testing.T) {
			s, db, runtime, item, admin := pluginOperationFixture(t, model.ServerActionRestart)
			ctx := WithActor(t.Context(), admin)
			run := invokePluginOperation(t, s, admin, item)

			switch change {
			case "disable and re-enable":
				disabled, err := s.Disable(ctx, item.Manifest.ID, item.Revision)
				if err != nil {
					t.Fatal(err)
				}

				if _, err := s.Enable(ctx, item.Manifest.ID, disabled.Revision, plugins.Approval{Digest: item.Digest, Permissions: item.Manifest.Permissions}); err != nil {
					t.Fatal(err)
				}
			case "demote approver":
				if err := db.ORM().Model(&database.User{}).Where("id = ?", admin.UserID).Update("role_id", database.UserRole).Error; err != nil {
					t.Fatal(err)
				}
			case "expire":
				run.CreatedAt = 1
			}

			if err := processQueued(ctx, fixtureActivity(t, s), run); err != nil {
				t.Fatal(err)
			}

			saved, err := fixtureActivity(t, s).Store.Run(ctx, run.ID)
			if err != nil || runtime.calls != 0 || saved.State != execution.Failed {
				t.Fatal("invalidated request reached Spark", runtime.calls, saved, err)
			}
		})
	}
}
