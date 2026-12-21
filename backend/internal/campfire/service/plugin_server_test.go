package service

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

func pluginServerFixture(t *testing.T) (*PluginService, *database.Database, *activityConnectivity) {
	t.Helper()

	activity, db, _, _ := activityFixture(t)
	d := activity.deployment
	s := NewPluginService(db.ORM(), t.TempDir(), d)
	ctx := t.Context()

	if err := db.ORM().Model(&database.Server{}).Where("id = ?", "game").Update("game_integration", true).Error; err != nil {
		t.Fatal(err)
	}

	online := &activityConnectivity{}
	online.online.Store(true)
	d.Sparks.connectivity = online
	d.WithGameState(&GameIntegrationService{Servers: d.Servers})
	d.cacheStatus("node", model.RuntimeStatus{ServerID: "game", State: model.RuntimeStateRunning})

	now := time.Now()
	usage := model.ResourceUsage{
		ServerID: "game", State: model.RuntimeStateRunning, SampledAt: now.Unix(),
		CPUPercent: new(0.0), MemoryBytes: new(int64(55)), DiskSampledAt: now.Unix(), DiskBytes: new(int64(90)),
	}

	sample := database.ServerResourceSample{ServerID: "game", SparkID: "node", CollectedAt: now.Unix(), ReceivedAt: now.Unix(), Usage: usage}
	if err := d.History.Store.Save(ctx, []database.ServerResourceSample{sample}, nil); err != nil {
		t.Fatal(err)
	}

	return s, db, online
}

func publishPluginGameState(t *testing.T, s *PluginService, state *model.GameState) {
	t.Helper()

	frame := protocol.GameFrame{ServerID: "game", Publication: model.GamePublication{Version: 1, State: state}}
	if err := s.deployment.gameState.Receive(t.Context(), "node", frame); err != nil {
		t.Fatal(err)
	}
}

func TestPluginPageContextReadPermissions(t *testing.T) {
	s, _, _ := pluginServerFixture(t)
	t.Cleanup(s.Close)
	ctx := t.Context()
	publishPluginGameState(t, s, &model.GameState{Players: new(0), Fields: map[string]any{"map": "Forest"}})

	for _, tc := range []struct {
		name, permission string
	}{
		{"metrics", plugins.PermissionServerMetrics},
		{"game_state", plugins.PermissionServerGameState},
		{"none", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := plugins.Manifest{
				ID: "club." + tc.name, Name: "Club", Schema: 1, APIVersion: 1, Version: "1.0.0",
				Permissions: []string{plugins.PermissionPages},
				Pages:       []plugins.Page{{ID: "stats", Name: "Stats", Entry: "ui/stats.html", Location: "server"}},
			}
			if tc.permission != "" {
				m.Permissions = append(m.Permissions, tc.permission)
			}

			item := plugins.Installation{
				Manifest: m, Generation: "initial", Digest: "package", ModuleDigest: "module",
				State: plugins.Installed, ServerIDs: []string{"game"},
			}
			if err := s.store.Create(ctx, item); err != nil {
				t.Fatal(err)
			}

			item.State = plugins.Enabled
			if err := s.saveInstallation(ctx, &item); err != nil {
				t.Fatal(err)
			}

			target := repository.PageTarget{PluginID: m.ID, Revision: item.Generation, ServerID: "game", PageID: "stats"}

			info, err := s.PageServer(ctx, Principal{UserID: 2}, target)
			if tc.permission == "" {
				if !errors.Is(err, repository.ErrAccessDenied) {
					t.Fatal("page without a read grant should be denied", err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			body, err := json.Marshal(info)
			if err != nil {
				t.Fatal(err)
			}

			var response map[string]json.RawMessage
			if err := json.Unmarshal(body, &response); err != nil || len(response) != 1 || response[tc.name] == nil {
				t.Fatal("expected only the granted snapshot, without server identity", string(body), err)
			}

			if tc.permission == plugins.PermissionServerMetrics {
				if info.Metrics == nil || info.Metrics.MemoryBytes == nil || *info.Metrics.MemoryBytes != 55 {
					t.Fatal("missing current metrics", string(body))
				}
			} else if game := info.GameState; game == nil || game.Players == nil || *game.Players != 0 || game.Fields["map"] != "Forest" {
				t.Fatal("missing player count or custom game field", string(body))
			}
		})
	}
}

func TestPluginServerInfoGrantsAndFreshness(t *testing.T) {
	s, db, online := pluginServerFixture(t)
	d := s.deployment
	ctx := t.Context()
	state := &model.GameState{Players: new(0), Capacity: new(24), Fields: map[string]any{"game_version": "1.1", "players": []any{"Sam"}}}
	publishPluginGameState(t, s, state)

	legacy, err := s.serverInfo(ctx, "game", plugins.Manifest{Permissions: []string{"servers.read", "events.game"}})
	if err != nil || legacy.Name != "Game" || legacy.GameState != nil || legacy.Metrics != nil || legacy.Settings != nil {
		t.Fatal("existing plugin access changed", legacy, err)
	}

	grants := plugins.Manifest{Permissions: []string{"servers.game_state", "servers.metrics", "servers.settings"}}

	info, err := s.serverInfo(ctx, "game", grants)
	if err != nil || info.ID != "game" || info.Name != "" || info.State != "" {
		t.Fatal("projection did not respect basic grant", info, err)
	}

	if info.Settings == nil || info.Settings.MemoryMB != 128 || info.Settings.RestartPolicy != "unless-stopped" || !info.Settings.GameIntegration {
		t.Fatal("incorrect server settings", info.Settings)
	}

	if info.Metrics == nil || *info.Metrics.CPUPercent != 0 || *info.Metrics.MemoryBytes != 55 || *info.Metrics.DiskBytes != 90 {
		t.Fatal("valid measurements lost", info.Metrics)
	}

	game := info.GameState
	if game == nil || *game.Players != 0 || *game.Capacity != 24 || game.Fields["game_version"] != "1.1" {
		t.Fatal("built-in and custom game fields not projected together", game)
	}

	names, ok := game.Fields["players"].([]any)
	if !ok || len(names) != 1 || names[0] != "Sam" {
		t.Fatal("custom player list lost or confused with built-in count", game)
	}

	publishPluginGameState(t, s, &model.GameState{})

	if empty, err := s.serverInfo(ctx, "game", grants); err != nil || empty.GameState != nil || game.Fields["game_version"] != "1.1" {
		t.Fatal("clearing live state must leave the earlier invocation intact", empty, err)
	}

	d.gameState.now = func() time.Time { return time.Now().Add(-gamePublicationFreshFor) }

	publishPluginGameState(t, s, state)

	if expired, err := s.serverInfo(ctx, "game", grants); err != nil || expired.GameState != nil || expired.Metrics == nil {
		t.Fatal("expired game state or missing live metrics", expired, err)
	}

	d.gameState.now = nil

	publishPluginGameState(t, s, state)
	online.online.Store(false)

	if offline, err := s.serverInfo(ctx, "game", grants); err != nil || offline.GameState != nil || offline.Metrics != nil || offline.Settings == nil {
		t.Fatal("offline server exposed live readings or lost saved settings", offline, err)
	}

	online.online.Store(true)
	d.cacheStatus("node", model.RuntimeStatus{ServerID: "game", State: model.RuntimeStateStopped})

	if stopped, err := s.serverInfo(ctx, "game", grants); err != nil || stopped.GameState != nil {
		t.Fatal("stopped server exposed old game state", stopped, err)
	}

	d.cacheStatus("node", model.RuntimeStatus{ServerID: "game", State: model.RuntimeStateRunning})

	if err := db.ORM().Model(&database.Server{}).Where("id = ?", "game").Update("game_integration", false).Error; err != nil {
		t.Fatal(err)
	}

	if disabled, err := s.serverInfo(ctx, "game", grants); err != nil || disabled.GameState != nil || disabled.Metrics == nil {
		t.Fatal("disabled integration leaked a previous publication", disabled, err)
	}
}

func TestPluginServerStateAndGameShareRuntimeObservation(t *testing.T) {
	s, _, _ := pluginServerFixture(t)
	d := s.deployment
	publishPluginGameState(t, s, &model.GameState{Players: new(3)})

	grants := plugins.Manifest{Permissions: []string{"servers.read", "servers.game_state"}}

	for _, tc := range []struct {
		name, spark string
		age         time.Duration
		state, want model.RuntimeState
	}{
		{"still valid", "node", 12 * time.Second, model.RuntimeStateRunning, model.RuntimeStateRunning},
		{"stopped", "node", 0, model.RuntimeStateStopped, model.RuntimeStateStopped},
		{"previous placement", "other", 0, model.RuntimeStateRunning, model.RuntimeStateUnknown},
		{"future observation", "node", -time.Minute, model.RuntimeStateRunning, model.RuntimeStateUnknown},
		{"expired", "node", runtimeStatusLifetime, model.RuntimeStateRunning, model.RuntimeStateUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.cacheStatus(tc.spark, model.RuntimeStatus{ServerID: "game", State: tc.state})
			d.observed["game"] = time.Now().Add(-tc.age)

			info, err := s.serverInfo(t.Context(), "game", grants)
			if err != nil || info.State != string(tc.want) || (info.GameState != nil) != (tc.want == model.RuntimeStateRunning) {
				t.Fatal("inconsistent runtime and game state", info, err)
			}
		})
	}
}

func TestPluginWorkerStoresCurrentGameState(t *testing.T) {
	s, db, _ := pluginServerFixture(t)
	ctx := t.Context()
	m := plugins.Manifest{
		ID: "example.report", Schema: 1, APIVersion: 1, Name: "Report", Version: "1.0.0",
		Permissions: []string{plugins.PermissionServerGameState, plugins.PermissionStorage},
		Actions:     []plugins.Action{{ID: "report", Name: "Report", Triggers: []plugins.ActionMode{plugins.ActionManual}}},
	}

	// handle() calls put("game_state", read("server.game_state")) using a
	// 1 KiB buffer at offset 32. Neither servers.read nor events.game is granted.
	module := []byte("\x00asm\x01\x00\x00\x00" +
		"\x01\x0d\x02\x60\x00\x01\x7f\x60\x04\x7f\x7f\x7f\x7f\x01\x7f" +
		"\x02\x20\x02\x08campfire\x04read\x00\x01\x08campfire\x03put\x00\x01" +
		"\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x02" +
		"\x0a\x17\x01\x15\x00\x41\x07\x41\x0a\x41\x20\x41\x00\x41\x11\x41\x20\x41\x80\x08\x10\x00\x10\x01\x0b" +
		"\x0b\x17\x01\x00\x41\x00\x0b\x11server.game_state")

	installed, err := s.Install(ctx, pluginModuleBundle(t, m, module))
	if err != nil {
		t.Fatal(err)
	}

	configured, err := s.Configure(ctx, m.ID, installed.Revision, plugins.Config{Digest: installed.Digest, ServerIDs: []string{"game"}})
	if err != nil {
		t.Fatal(err)
	}

	enabled, err := s.Enable(ctx, m.ID, configured.Revision, plugins.Approval{Digest: installed.Digest, Permissions: m.Permissions})
	if err != nil {
		t.Fatal(err)
	}

	admin, err := s.deployment.Activity.principal(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}

	publishPluginGameState(t, s, &model.GameState{Players: new(1)})

	if _, err := s.RunAction(ctx, admin, m.ID, enabled.Revision, "game", "report"); err != nil {
		t.Fatal(err)
	}

	// The guest should see the publication at execution, not enqueue time.
	publishPluginGameState(t, s, &model.GameState{Players: new(3), Fields: map[string]any{"game_version": "1.2"}})

	if claimed, err := s.deliverPlugin(ctx); err != nil || !claimed {
		t.Fatal("expected a delivery attempt", claimed, err)
	}

	var stored database.PluginValue
	if err := db.ORM().Where("plugin_id = ? AND key = ?", m.ID, "game_state").Take(&stored).Error; err != nil {
		t.Fatal(err)
	}

	var game pluginruntime.ServerGameState
	if err := json.Unmarshal(stored.Value, &game); err != nil || game.Players == nil || *game.Players != 3 || game.Fields["game_version"] != "1.2" {
		t.Fatalf("guest stored %q: %v", stored.Value, err)
	}
}

func TestPluginGameStateAndMetricsShareSampleBoundary(t *testing.T) {
	s, _, _ := pluginServerFixture(t)
	d := s.deployment
	d.History.Interval = 10 * time.Second
	now := time.Unix(1000, 0)
	d.gameState.now = func() time.Time { return now }

	publishPluginGameState(t, s, &model.GameState{Players: new(3)})

	for _, age := range []int64{29, 30, 31} {
		usage := model.ResourceUsage{
			ServerID: "game", State: model.RuntimeStateRunning, SampledAt: now.Unix() - age,
			SampleAgeSeconds: age, CPUPercent: new(25.0),
		}
		metrics := pluginMetrics(usage, 10)
		game := d.pluginGameState("game", "node", usage, now.Unix())
		monitor := d.monitoredGame("game", "node", usage, 10, now.Unix())

		want := age <= 30
		if (metrics != nil) != want || (game != nil) != want || (monitor != nil && monitor.State != nil) != want {
			t.Fatalf("sample age %d: metrics=%+v game=%+v monitoring=%+v", age, metrics, game, monitor)
		}
	}
}

func TestPluginMeasurementsExpireIndependently(t *testing.T) {
	u := model.ResourceUsage{SampledAt: 1, CPUPercent: new(10.0), DiskSampledAt: 1, DiskBytes: new(int64(0)), SampleAgeSeconds: 40, DiskAgeSeconds: 120}
	if m := pluginMetrics(u, 10); m == nil || m.CPUPercent != nil || m.DiskBytes == nil || *m.DiskBytes != 0 || m.DiskAccounting != model.DiskAccountingLogical {
		t.Fatal("stale container or missing fresh disk reading", m)
	}

	u.SampleAgeSeconds, u.DiskAgeSeconds = 0, 121
	u.DiskAccounting = model.DiskAccountingQgroup

	if m := pluginMetrics(u, 10); m == nil || m.CPUPercent == nil || m.DiskBytes != nil || m.DiskAccounting != "" {
		t.Fatal("stale disk or missing fresh container reading", m)
	}

	u.ContainerError = "internal diagnostic"
	if pluginMetrics(u, 10) != nil {
		t.Fatal("unavailable readings should not produce a snapshot")
	}

	u.DiskAgeSeconds = 180
	if m := pluginMetrics(u, 60); m == nil || m.DiskBytes == nil || m.DiskAccounting != model.DiskAccountingQgroup {
		t.Fatal("disk window did not follow the longer collection interval", m)
	}

	u.ContainerError = ""
	u.DiskError = "counter unavailable"

	if m := pluginMetrics(u, 60); m == nil || m.DiskBytes != nil || m.DiskAccounting != "" {
		t.Fatal("failed disk counter exposed a reading or accounting method", m)
	}

	u.DiskError = ""
	u.DiskBytes = nil

	if m := pluginMetrics(u, 60); m == nil || m.DiskAccounting != "" {
		t.Fatal("accounting method without a disk measurement", m)
	}
}
