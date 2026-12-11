package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Scan uses GORM's Row processor, which has not consumed the rows when its
// callbacks run. Trace reports RowsAffected after Scan finishes instead.
type catalogReadTrace struct {
	logger.Interface
	selects, archiveRows int
}

func traceCatalogReads(t *testing.T, db *gorm.DB) *catalogReadTrace {
	t.Helper()

	trace := &catalogReadTrace{Interface: db.Logger}
	db.Logger = trace

	t.Cleanup(func() { db.Logger = trace.Interface })

	return trace
}

func (l *catalogReadTrace) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	sql, rows := fc()

	fields := strings.Fields(strings.ToLower(sql))
	if len(fields) > 0 && (fields[0] == "select" || fields[0] == "with") {
		l.selects++

		for i, word := range fields {
			if word == "from" && i+1 < len(fields) && strings.Trim(fields[i+1], "`\"") == "backups" {
				l.archiveRows += int(rows)
				break
			}
		}
	}

	l.Interface.Trace(ctx, begin, func() (string, int64) { return sql, rows }, err)
}

func TestBackupCatalogFiltersServerPermissions(t *testing.T) {
	f := newAccessFixture(t)
	ownerUser, owner := f.user("owner", database.UserRole)
	_, member := f.user("member", database.UserRole)
	_, outsider := f.user("outsider", database.UserRole)
	_, _, input := serverFixture(t, f.admin)
	input.MemoryMB, input.DiskMB = 512, 1024
	servers := make([]model.Server, 0, 2)

	for i := range 2 {
		input.Name = fmt.Sprintf("Server %d", i+1)
		input.Ports[0].HostPort = 25565 + i
		response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

		var server model.Server
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
			t.Fatal("create server", response.Code, response.Body)
		}

		servers = append(servers, server)
	}

	endpoint := "/api/v1/servers/" + servers[0].ID
	expectAccess(t, f.admin, "PUT", endpoint+"/owner", fmt.Sprintf(`{"user_id":%d}`, ownerUser.ID), http.StatusOK)
	expectAccess(t, owner, "POST", endpoint+"/members", fmt.Sprintf(`{"username":"member","role_id":%d}`, database.OperatorRole), http.StatusOK)

	f.runtime.files = func(q model.FileRequest) (model.FileResult, error) {
		return model.FileResult{ServerID: q.ServerID, Entries: []model.FileEntry{{Name: "snapshot.tar.gz", Kind: model.FileKindFile, Size: 4, ModifiedAt: time.Now()}}}, nil
	}
	orm := f.db.ORM()
	trace := traceCatalogReads(t, orm)
	_, multiServerMember := f.user("multi-server-member", database.UserRole)

	var firstServerReads int

	for i, server := range servers {
		expectAccess(t, f.admin, "POST", "/api/v1/servers/"+server.ID+"/members", fmt.Sprintf(`{"username":"multi-server-member","role_id":%d}`, database.OperatorRole), http.StatusOK)
		expectAccess(t, f.admin, "GET", "/api/v1/servers/"+server.ID+"/backups", "", http.StatusOK)

		trace.selects = 0

		expectAccess(t, multiServerMember, "GET", "/api/v1/backups", "", http.StatusOK)

		if i == 0 {
			firstServerReads = trace.selects
		} else if trace.selects > firstServerReads {
			t.Fatalf("adding a server with an archive increased catalog reads: %d -> %d", firstServerReads, trace.selects)
		}
	}

	checkCatalog := func(handler http.Handler, serverIDs []string, canDownload bool) {
		t.Helper()

		trace.archiveRows = 0
		response := request(handler, "GET", "/api/v1/backups", "")

		var catalog []model.CatalogBackup
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &catalog) != nil || catalog == nil || len(catalog) != len(serverIDs) {
			t.Fatal("unexpected catalog", response.Code, response.Body)
		}

		if trace.archiveRows != len(serverIDs) {
			t.Fatalf("catalog fetched %d archive rows for %d visible archives", trace.archiveRows, len(serverIDs))
		}

		for _, entry := range catalog {
			if !canDownload && (entry.CanEdit || entry.CanDelete || entry.CanCreateServer) {
				t.Fatal("read-only access exposed a write capability", entry)
			}

			if !slices.Contains(serverIDs, entry.ServerID) || entry.CanDownload != canDownload {
				t.Fatal("catalog ignored server permissions", entry)
			}
		}

		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("permission-filtered catalog was cacheable")
		}
	}

	expectAccess(t, f.panel, "GET", "/api/v1/backups", "", http.StatusUnauthorized)
	checkCatalog(f.admin, []string{servers[0].ID, servers[1].ID}, true)
	checkCatalog(owner, []string{servers[0].ID}, true)
	checkCatalog(member, []string{servers[0].ID}, true)
	checkCatalog(outsider, nil, false)

	scopes, err := json.Marshal(accessperm.Expand([]model.PermissionID{accessperm.ServerBackupsRead}))
	if err != nil {
		t.Fatal(err)
	}

	_, readToken := createTestAPIToken(t, owner, string(scopes))
	checkCatalog(bearerAPI(f.panel, readToken), []string{servers[0].ID}, false)

	scopes, err = json.Marshal([]model.PermissionID{accessperm.ServerView})
	if err != nil {
		t.Fatal(err)
	}

	_, viewToken := createTestAPIToken(t, f.admin, string(scopes))
	checkCatalog(bearerAPI(f.panel, viewToken), nil, false)

	response := request(f.admin, "POST", "/api/v1/roles", fmt.Sprintf(`{"name":"Backup viewer","scope":"server","permissions":[%q]}`, accessperm.ServerBackupsRead))

	var role service.RoleView
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &role) != nil {
		t.Fatal("create backup role", response.Code, response.Body)
	}

	expectAccess(t, owner, "POST", endpoint+"/members", fmt.Sprintf(`{"username":"member","role_id":%d}`, role.ID), http.StatusOK)
	checkCatalog(member, []string{servers[0].ID}, false)
	expectAccess(t, member, "GET", endpoint+"/backups/snapshot.tar.gz", "", http.StatusForbidden)
	expectAccess(t, f.admin, "PUT", fmt.Sprintf("/api/v1/roles/%d", role.ID), fmt.Sprintf(`{"name":"Backup viewer","scope":"server","permissions":[%q]}`, accessperm.ServerView), http.StatusOK)
	checkCatalog(member, nil, false)
	expectAccess(t, member, "GET", endpoint+"/backups", "", http.StatusForbidden)
	expectAccess(t, f.admin, "POST", endpoint+"/access/grants", fmt.Sprintf(`{"role_id":%d,"access_role_id":%d}`, database.UserRole, database.OperatorRole), http.StatusNoContent)
	checkCatalog(member, []string{servers[0].ID}, true)
	checkCatalog(outsider, []string{servers[0].ID}, true)

	// A matching account grant must not override the owner's own role.
	if err := orm.Where("role_id = ?", database.OwnerRole).Delete(&database.RolePermission{}).Error; err != nil {
		t.Fatal(err)
	}

	checkCatalog(owner, nil, false)
}
