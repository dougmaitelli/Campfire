package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/service"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestScheduleReadCannotMixOldAccessWithNewData(t *testing.T) {
	f := newAccessFixture(t)
	spark, ember, _ := serverFixture(t, f.admin)
	writer := f.db.ORM()
	// A deferred WAL reader allows a second connection to commit between reads.
	var file string
	if err := writer.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file).Error; err != nil {
		t.Fatal(err)
	}

	reader, err := gorm.Open(sqlite.Open(file))
	if err != nil {
		t.Fatal(err)
	}

	pool, err := reader.DB()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = pool.Close() })

	panel := api.New(nil, nil, nil).WithActivity(service.NewActivityService(repository.NewActivityRepository(reader), nil, f.auth))
	f.admin = authenticatedTestAPI(t, f.db, panel)
	f.panel = panel.Handler()
	member, regular := f.user("former-reader", database.UserRole)

	server := database.Server{ID: "game", Name: "Game", SparkID: spark.ID, EmberID: ember.ID, OwnerUserID: &member.ID}
	if err := writer.Omit("Spark", "Ember", "Owner").Create(&server).Error; err != nil {
		t.Fatal(err)
	}

	changed := false

	if err := reader.Callback().Query().Before("gorm:query").Register("test:transfer-before-list", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "schedules" {
			return
		}

		changed = true

		if err := writer.Model(&server).Update("owner_user_id", 1).Error; err != nil {
			t.Fatal(err)
		}

		schedule := database.Schedule{ID: "private", Name: "New owner's schedule", ServerID: server.ID, Action: "restart", RunAsUserID: 1}
		if err := writer.Omit("Server").Create(&schedule).Error; err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}

	response := request(regular, "GET", "/api/v1/schedules", "")
	if !changed || response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "[]" {
		t.Fatal("former owner read a schedule created after transfer", changed, response.Code, response.Body)
	}
}

type executionHistoryItem struct {
	database.ScheduleRun
	CanRetryOperation *bool `json:"can_retry_operation"`
}

func TestScheduleHistoryReportsRetryEligibility(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	spark, ember, _ := serverFixture(t, f.admin)
	owner, regular := f.user("history-runner", database.UserRole)

	server := database.Server{ID: "world", Name: "World", SparkID: spark.ID, EmberID: ember.ID, OwnerUserID: &owner.ID}
	if err := f.db.ORM().Omit("Spark", "Ember", "Owner").Create(&server).Error; err != nil {
		t.Fatal(err)
	}

	store := repository.NewActivityRepository(f.db.ORM())

	for _, run := range []database.ScheduleRun{
		{ID: "failed", State: "failed", Action: "restart", RetryOf: "previous"},
		{ID: "interrupted", State: "interrupted", Action: "backup"},
		{ID: "succeeded", State: "succeeded", Action: "restart"},
		{ID: "command", State: "failed", Action: "command"},
		{ID: "plugin", State: "failed", Action: "restart", PluginID: "example.action"},
	} {
		run.ServerID, run.ScheduleID = server.ID, "schedule"
		if err := store.CreateRun(t.Context(), &run); err != nil {
			t.Fatal(err)
		}
	}

	check := func(t *testing.T, handler http.Handler, restart, backup bool) {
		t.Helper()

		response := request(handler, "GET", "/api/v1/schedules/executions", "")

		var page pagination.Page[executionHistoryItem]
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 5 {
			t.Fatal(response.Code, response.Body)
		}

		for _, item := range page.Items {
			want := item.ID == "failed" && restart || item.ID == "interrupted" && backup
			if item.CanRetryOperation == nil || *item.CanRetryOperation != want {
				t.Errorf("%s: expected can_retry_operation=%t", item.ID, want)
			}
		}
	}

	_, reader := createTestAPIToken(t, f.admin, `["server.view","server.schedules.read"]`)
	_, runner := createTestAPIToken(t, regular, `["server.view","server.schedules.run"]`)

	t.Run("admin", func(t *testing.T) { check(t, f.admin, true, true) })
	t.Run("owner", func(t *testing.T) { check(t, regular, true, true) })
	t.Run("read-only admin token", func(t *testing.T) { check(t, bearerAPI(f.panel, reader), false, false) })
	t.Run("runner without backup creation", func(t *testing.T) { check(t, bearerAPI(f.panel, runner), true, false) })

	// Retry checks live permissions before disclosing an ineligible state.
	const executions = "/api/v1/schedules/executions/"

	expectAccess(t, bearerAPI(f.panel, reader), "POST", executions+"succeeded/retry", "", http.StatusForbidden)
	expectAccess(t, f.admin, "POST", executions+"succeeded/retry", "", http.StatusBadRequest)
	expectAccess(t, bearerAPI(f.panel, runner), "POST", executions+"interrupted/retry", "", http.StatusForbidden)

	if err := repository.NewServerRepository(f.db.ORM()).Delete(t.Context(), server.ID); err != nil {
		t.Fatal(err)
	}

	t.Run("retained after deletion", func(t *testing.T) { check(t, f.admin, false, false) })
}

func TestScheduleReadsBatchServerPermissions(t *testing.T) {
	f := newAccessFixture(t)
	spark, ember, _ := serverFixture(t, f.admin)
	servers := service.NewServerService(repository.NewServerRepository(f.db.ORM()), nil)
	store := repository.NewActivityRepository(f.db.ORM())
	panel := api.New(nil, nil, servers).WithActivity(service.NewActivityService(store, nil, f.auth))
	f.admin = authenticatedTestAPI(t, f.db, panel)
	f.panel = panel.Handler()
	member, regular := f.user("schedule-reader", database.UserRole)

	addServer := func(index int) {
		t.Helper()

		owner := int64(1)
		id := fmt.Sprintf("history-server-%02d", index)

		row := database.Server{ID: id, Name: id, SparkID: spark.ID, EmberID: ember.ID, OwnerUserID: &owner, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		if err := f.db.ORM().Omit("Spark", "Ember", "Owner").Create(&row).Error; err != nil {
			t.Fatal(err)
		}

		grant := database.ServerAccessGrant{ServerID: id, UserID: &member.ID, AccessRoleID: database.OperatorRole}
		if err := f.db.ORM().Omit("User", "Role", "AccessRole").Create(&grant).Error; err != nil {
			t.Fatal(err)
		}

		for _, suffix := range []string{"-a", "-b"} {
			schedule := database.Schedule{ID: id + suffix, ServerID: id, Name: "Restart", Action: "restart", RunAsUserID: 1}
			if err := f.db.ORM().Omit("Server").Create(&schedule).Error; err != nil {
				t.Fatal(err)
			}
		}

		if err := store.CreateRun(t.Context(), &database.ScheduleRun{ID: id, ServerID: id, ScheduleID: id + "-a", Action: "restart", State: "failed", CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	addServer(0)

	var reads atomic.Int64

	count := func(*gorm.DB) { reads.Add(1) }
	if err := f.db.ORM().Callback().Query().After("gorm:query").Register("test:execution-reads", count); err != nil {
		t.Fatal(err)
	}

	if err := f.db.ORM().Callback().Row().After("gorm:row").Register("test:execution-reads", count); err != nil {
		t.Fatal(err)
	}

	readPage := func(handler http.Handler, total int64, wantRetry bool) int64 {
		t.Helper()
		reads.Store(0)

		response := request(handler, "GET", "/api/v1/schedules/executions?page_size=25", "")

		var page pagination.Page[executionHistoryItem]
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || int64(len(page.Items)) != total || page.Pagination.TotalItems != total {
			t.Fatal(response.Code, response.Body)
		}

		for _, item := range page.Items {
			if item.CanRetryOperation == nil || *item.CanRetryOperation != wantRetry {
				t.Fatalf("%s: expected can_retry_operation=%t", item.ID, wantRetry)
			}
		}

		return reads.Load()
	}
	readSchedules := func(handler http.Handler, total int) int64 {
		t.Helper()
		reads.Store(0)

		response := request(handler, "GET", "/api/v1/schedules", "")

		var items []database.Schedule
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &items) != nil || len(items) != total {
			t.Fatal(response.Code, len(items))
		}

		return reads.Load()
	}
	adminSchedules := readSchedules(f.admin, 2)
	memberSchedules := readSchedules(regular, 2)
	adminReads := readPage(f.admin, 1, true)
	memberReads := readPage(regular, 1, false)

	for i := 1; i < 25; i++ {
		addServer(i)
	}

	if got := readPage(f.admin, 25, true); got != adminReads {
		t.Fatalf("admin history queries grew from %d to %d", adminReads, got)
	}

	if got := readPage(regular, 25, false); got != memberReads {
		t.Fatalf("member history queries grew from %d to %d", memberReads, got)
	}

	if got := readSchedules(f.admin, 50); got != adminSchedules {
		t.Errorf("admin schedule queries grew from %d to %d", adminSchedules, got)
	}

	if got := readSchedules(regular, 50); got != memberSchedules {
		t.Errorf("member schedule queries grew from %d to %d", memberSchedules, got)
	}
}
