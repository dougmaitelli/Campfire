package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"
)

func TestServerSummaryPagesUseEffectiveAccess(t *testing.T) {
	f := newAccessFixture(t)
	user, browser := f.user("summary-reader", database.UserRole)
	spark, ember, _ := serverFixture(t, f.admin)
	_, viewToken := createTestAPIToken(t, browser, `["server.view"]`)
	_, deniedToken := createTestAPIToken(t, f.admin, `["sparks.manage"]`)
	_, preview := previewAs(t, f.admin, user.ID)

	// Include inaccessible records between visible ones in the inventory ordering.
	for _, id := range []string{"f", "e", "d", "c", "b", "a"} {
		server := database.Server{ID: id, Name: "Game " + id, SparkID: spark.ID, EmberID: ember.ID, CreatedAt: "2026-01-01T00:00:00Z", Variables: map[string]string{"PRIVATE": "not part of a summary"}}
		if id == "b" {
			server.OwnerUserID = &user.ID
		}

		if err := f.db.ORM().Omit("Spark", "Ember", "Owner").Create(&server).Error; err != nil {
			t.Fatal(err)
		}
	}

	grants := []database.ServerAccessGrant{
		{ServerID: "b", RoleID: &user.RoleID, AccessRoleID: database.OperatorRole}, // ownership wins
		{ServerID: "d", UserID: &user.ID, AccessRoleID: database.OperatorRole},
		{ServerID: "f", RoleID: &user.RoleID, AccessRoleID: database.OperatorRole},
		{ServerID: "f", UserID: &user.ID, AccessRoleID: database.OperatorRole}, // count once
	}
	if err := f.db.ORM().Omit("User", "Role", "AccessRole").Create(&grants).Error; err != nil {
		t.Fatal(err)
	}

	f.runtime.status = func(q model.RuntimeRequest) (model.RuntimeStatus, error) {
		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateRunning, Logs: "private console"}, nil
	}
	expectAccess(t, f.admin, "GET", "/api/v1/servers/b/status", "", http.StatusOK)
	calls := f.runtime.calls.Load()

	const endpoint = "/api/v1/servers/summary"

	check := func(handler http.Handler, number int, total int64, ids ...string) {
		t.Helper()

		resp := request(handler, "GET", fmt.Sprintf("%s?page=%d&page_size=2", endpoint, number), "")

		var page pagination.Page[struct {
			ID     string             `json:"id"`
			Name   string             `json:"name"`
			Status model.RuntimeState `json:"status"`
		}]

		decoder := json.NewDecoder(resp.Body)
		decoder.DisallowUnknownFields() // configurations, grants and runtime details must not leak

		if resp.Code != http.StatusOK {
			t.Fatal(resp.Code, resp.Body)
		}

		if err := decoder.Decode(&page); err != nil {
			t.Fatal(err)
		}

		meta := pagination.Metadata{Page: number, PageSize: 2, TotalItems: total, TotalPages: (total + 1) / 2}
		if page.Pagination != meta || page.Items == nil || len(page.Items) != len(ids) {
			t.Fatalf("wrong visible inventory page: %+v", page)
		}

		for i, id := range ids {
			status := model.RuntimeStateUnknown
			if id == "b" {
				status = model.RuntimeStateRunning
			}

			if item := page.Items[i]; item.ID != id || item.Name != "Game "+id || item.Status != status {
				t.Fatalf("unexpected summary at index %d: %+v", i, item)
			}
		}
	}

	limited := bearerAPI(f.panel, viewToken)
	check(limited, 1, 3, "b", "d")
	check(limited, 2, 3, "f")
	check(limited, 3, 3)
	check(preview, 1, 3, "b", "d")
	check(f.admin, 1, 6, "a", "b")
	check(bearerAPI(f.panel, deniedToken), 1, 0)
	expectAccess(t, browser, "GET", endpoint+"?page_size=101", "", http.StatusBadRequest)

	if err := f.db.ORM().Where("server_id = ? AND user_id = ?", "d", user.ID).Delete(&database.ServerAccessGrant{}).Error; err != nil {
		t.Fatal(err)
	}

	check(limited, 1, 2, "b", "f")

	if err := f.db.ORM().Where("role_id = ?", database.OwnerRole).Delete(&database.RolePermission{}).Error; err != nil {
		t.Fatal(err)
	}

	check(browser, 1, 1, "f")
	check(f.admin, 1, 0)

	if f.runtime.calls.Load() != calls {
		t.Fatal("summary reads contacted Spark")
	}
}
