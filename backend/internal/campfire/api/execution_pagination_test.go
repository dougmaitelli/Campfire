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

		if err := store.CreateRun(t.Context(), &database.ScheduleRun{ID: id, ServerID: id, ScheduleID: id + "-a", State: "succeeded", CreatedAt: 1}); err != nil {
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

	readPage := func(handler http.Handler, total int64) int64 {
		t.Helper()
		reads.Store(0)

		response := request(handler, "GET", "/api/v1/schedules/executions?page_size=1", "")

		var page pagination.Page[database.ScheduleRun]
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Pagination.TotalItems != total {
			t.Fatal(response.Code, response.Body)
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
	adminReads := readPage(f.admin, 1)
	memberReads := readPage(regular, 1)

	for i := 1; i < 25; i++ {
		addServer(i)
	}

	if got := readPage(f.admin, 25); got != adminReads {
		t.Fatalf("admin history queries grew from %d to %d", adminReads, got)
	}

	if got := readPage(regular, 25); got != memberReads {
		t.Fatalf("member history queries grew from %d to %d", memberReads, got)
	}

	if got := readSchedules(f.admin, 50); got != adminSchedules {
		t.Errorf("admin schedule queries grew from %d to %d", adminSchedules, got)
	}

	if got := readSchedules(regular, 50); got != memberSchedules {
		t.Errorf("member schedule queries grew from %d to %d", memberSchedules, got)
	}
}
