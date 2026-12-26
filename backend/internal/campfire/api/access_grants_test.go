package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func TestAccessGrantWriteIdentity(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.seededRegularUser(t, "creator")
	node, _, input := serverFixture(t, f.admin)

	check := func(handler http.Handler, endpoint, subject string, level, replacementLevel int64) {
		t.Helper()

		post := func(level int64, status int) string {
			t.Helper()

			body := fmt.Sprintf(`{%s,"access_role_id":%d}`, subject, level)
			response := request(handler, "POST", endpoint+"/grants", body)

			id := response.Header().Get("Campfire-Grant-ID")
			if response.Code != status || (status == http.StatusConflict && id != "") || (status == http.StatusNoContent && response.Body.Len() != 0) {
				t.Fatalf("%s POST: got %d, ID %q, %s", endpoint, response.Code, id, response.Body)
			}

			return id
		}
		assertStored := func(id string, level int64) {
			t.Helper()

			response := request(handler, "GET", endpoint, "")

			var access struct {
				Grants []struct {
					ID    int64
					Level int64 `json:"access_role_id"`
				}
			}
			if err := json.Unmarshal(response.Body.Bytes(), &access); err != nil || len(access.Grants) != 1 {
				t.Fatal(response.Body, err)
			}

			if stored := access.Grants[0]; stored.ID <= 0 || fmt.Sprint(stored.ID) != id || stored.Level != level {
				t.Fatalf("%s expected grant %s level %d, stored %+v", endpoint, id, level, stored)
			}
		}

		guarded := func(match int64) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Header.Set("If-Match", fmt.Sprintf(`"%d"`, match))
				handler.ServeHTTP(w, r)
			})
		}
		update := fmt.Sprintf(`{"access_role_id":%d}`, replacementLevel)
		restore := fmt.Sprintf(`{"access_role_id":%d}`, level)
		id := post(level, http.StatusNoContent)
		path := endpoint + "/grants/" + id

		post(replacementLevel, http.StatusConflict)
		assertStored(id, level)
		expectAccess(t, handler, "PUT", path, `{"access_role_id":1}`, http.StatusBadRequest)
		expectAccess(t, handler, "PUT", path, fmt.Sprintf(`{%s,"access_role_id":%d}`, subject, level), http.StatusBadRequest)
		expectAccess(t, guarded(0), "PUT", path, update, http.StatusBadRequest)
		expectAccess(t, guarded(level), "PUT", path, update, http.StatusNoContent)

		stale := level
		if stale == replacementLevel {
			stale++ // Sparks have only one valid level.
		}

		expectAccess(t, guarded(stale), "PUT", path, restore, http.StatusPreconditionFailed)
		expectAccess(t, guarded(stale), "DELETE", path, "", http.StatusPreconditionFailed)
		expectAccess(t, guarded(0), "DELETE", path, "", http.StatusBadRequest)
		assertStored(id, replacementLevel)
		expectAccess(t, handler, "PUT", path, restore, http.StatusNoContent)
		assertStored(id, level)
		expectAccess(t, guarded(level), "DELETE", path, "", http.StatusNoContent)
		expectAccess(t, guarded(level), "DELETE", path, "", http.StatusPreconditionFailed)
		expectAccess(t, guarded(level), "PUT", path, update, http.StatusPreconditionFailed)
		expectAccess(t, handler, "PUT", path, update, http.StatusNotFound)

		replacement := post(replacementLevel, http.StatusNoContent)
		if replacement == id {
			t.Fatal("replacement reused the removed grant ID")
		}

		expectAccess(t, handler, "PUT", path, restore, http.StatusNotFound)
		expectAccess(t, handler, "DELETE", path, "", http.StatusNoContent)
		assertStored(replacement, replacementLevel)
	}

	check(f.admin, "/api/v1/sparks/"+node.ID+"/access", `"username":"creator"`, 2, 2)

	response := request(creator, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil || response.Code != http.StatusCreated {
		t.Fatal(response.Body, err)
	}

	response = request(f.admin, "POST", "/api/v1/roles", `{"name":"Reader","scope":"server","permissions":["server.view"]}`)

	var role struct{ ID int64 }
	if err := json.Unmarshal(response.Body.Bytes(), &role); err != nil || response.Code != http.StatusCreated {
		t.Fatal(response.Body, err)
	}

	check(creator, "/api/v1/servers/"+server.ID+"/access", `"role_id":3`, 5, role.ID)
}

func TestUserAndRoleAccessGrants(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.seededRegularUser(t, "creator")
	_, viewer := f.seededRegularUser(t, "viewer")
	node, _, input := serverFixture(t, f.admin)
	sparkAccess := "/api/v1/sparks/" + node.ID + "/access"

	expectAccess(t, creator, "POST", "/api/v1/servers", configJSON(t, input), http.StatusForbidden)
	expectAccess(t, f.admin, "POST", sparkAccess+"/grants", `{"username":"creator","access_role_id":2}`, http.StatusNoContent)

	response := request(creator, "GET", "/api/v1/provisioning", "")
	if response.Code != http.StatusOK {
		t.Fatal("direct grant did not enable creation", response.Code, response.Body)
	}

	response = request(creator, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	endpoint := "/api/v1/servers/" + server.ID
	expectAccess(t, viewer, "GET", endpoint, "", http.StatusNotFound)
	expectAccess(t, creator, "POST", endpoint+"/access/grants", `{"role_id":3,"access_role_id":5}`, http.StatusNoContent)
	expectAccess(t, viewer, "GET", endpoint, "", http.StatusOK)
	response = request(viewer, "GET", "/api/v1/servers", "")

	var visible []model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &visible); err != nil || len(visible) != 1 {
		t.Fatal("role grant missing from server list", response.Body, err)
	}

	expectAccess(t, creator, "POST", endpoint+"/access/grants", `{"username":"viewer","role_id":3,"access_role_id":5}`, http.StatusBadRequest)
	expectAccess(t, creator, "POST", endpoint+"/access/grants", `{"username":"viewer","access_role_id":5}`, http.StatusNoContent)
	response = request(creator, "GET", endpoint+"/access", "")

	var access struct {
		Grants []struct {
			ID     int64
			RoleID *int64 `json:"role_id"`
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &access); err != nil || len(access.Grants) != 2 {
		t.Fatal(response.Body, err)
	}

	for _, grant := range access.Grants {
		if grant.RoleID != nil {
			path := fmt.Sprintf("%s/access/grants/%d", endpoint, grant.ID)
			expectAccess(t, viewer, "PUT", path, `{"access_role_id":5}`, http.StatusForbidden)
			expectAccess(t, creator, "DELETE", path, "", http.StatusNoContent)
		}
	}

	expectAccess(t, viewer, "GET", endpoint, "", http.StatusOK)

	for _, grant := range access.Grants {
		if grant.RoleID == nil {
			expectAccess(t, creator, "DELETE", fmt.Sprintf("%s/access/grants/%d", endpoint, grant.ID), "", http.StatusNoContent)
		}
	}

	expectAccess(t, viewer, "GET", endpoint, "", http.StatusNotFound)
	expectAccess(t, f.admin, "POST", sparkAccess+"/grants", `{"role_id":3,"access_role_id":2}`, http.StatusNoContent)
	expectAccess(t, viewer, "GET", "/api/v1/provisioning", "", http.StatusOK)
	expectAccess(t, viewer, "GET", "/api/v1/sparks", "", http.StatusForbidden)
}

func TestAllocateDeclaredPortOnCreate(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("creator", database.UserRole)
	spark, _, input := serverFixture(t, f.admin)
	endpoint := "/api/v1/sparks/" + spark.ID
	expectAccess(t, f.admin, "POST", endpoint+"/access/grants", `{"username":"creator","access_role_id":2}`, http.StatusNoContent)
	expectAccess(t, f.admin, "PATCH", endpoint, `{"port_allocations":[{"bind_ip":"0.0.0.0","start":25566,"end":25570,"protocol":"tcp"}]}`, http.StatusOK)

	create := func(handler http.Handler, status int) {
		t.Helper()

		body, err := json.Marshal(struct {
			model.ServerConfiguration
			Allocate []int `json:"allocate_port_mappings"`
		}{input, []int{0}})
		if err != nil {
			t.Fatal(err)
		}

		expectAccess(t, handler, "POST", "/api/v1/servers", string(body), status)
	}
	ranges := func() []model.PortAllocation {
		t.Helper()

		response := request(f.admin, "GET", endpoint, "")

		var saved model.Spark
		if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
			t.Fatal(err)
		}

		return saved.PortAllocations
	}

	create(creator, http.StatusForbidden)

	input.Ports[0].HostPort = 123

	create(f.admin, http.StatusBadRequest)

	input.Ports[0].HostPort = input.Ports[0].ContainerPort
	input.MemoryMB = 4096

	create(f.admin, http.StatusConflict)

	if len(ranges()) != 1 {
		t.Fatal("failed creation changed the Spark")
	}

	input.MemoryMB = 1024
	// Another operator narrowed the Spark after the wizard staged a wildcard bind.
	expectAccess(t, f.admin, "PATCH", endpoint, `{"port_allocations":[{"bind_ip":"127.0.0.1","start":25566,"end":25570,"protocol":"tcp"}]}`, http.StatusOK)
	create(f.admin, http.StatusConflict)

	if allocations := ranges(); len(allocations) != 1 || allocations[0].BindIP != "127.0.0.1" {
		t.Fatal("stale draft reintroduced a bind", allocations)
	}

	input.Ports[0].BindIP = "127.0.0.1"

	create(f.admin, http.StatusCreated)

	allocations := ranges()
	if len(allocations) != 2 || allocations[0].Start != 25566 || allocations[1] != (model.PortAllocation{BindIP: "127.0.0.1", Start: 25565, End: 25565, Protocol: model.NetworkTCP}) {
		t.Fatalf("unexpected Spark allocations: %+v", allocations)
	}

	var audits []database.AuditEvent
	if err := f.db.ORM().Where("action = ?", "spark.ports.allocate").Find(&audits).Error; err != nil {
		t.Fatal(err)
	}

	var saved database.Server
	if err := f.db.ORM().Where("spark_id = ?", spark.ID).Take(&saved).Error; err != nil {
		t.Fatal(err)
	}

	wantTarget := "spark:" + spark.ID + " server:" + saved.ID + " 127.0.0.1:25565/tcp"
	if len(audits) != 1 || audits[0].Outcome != audit.Succeeded || audits[0].Username != "admin" || audits[0].UserID == nil || audits[0].Target != wantTarget {
		t.Fatalf("unexpected allocation audit: %+v", audits)
	}
}

func TestAlreadyCoveredAllocationDoesNotAuditAnAddition(t *testing.T) {
	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)

	body, err := json.Marshal(struct {
		model.ServerConfiguration
		Allocate []int `json:"allocate_port_mappings"`
	}{input, []int{0}})
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, f.admin, "POST", "/api/v1/servers", string(body), http.StatusCreated)

	var count int64
	if err := f.db.ORM().Model(&database.AuditEvent{}).Where("action = ?", "spark.ports.allocate").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("unexpected allocation audit: %d, %v", count, err)
	}
}

func TestEditorPortRangesExcludeHiddenServersButKeepOwnBindings(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("creator", database.UserRole)
	node, _, input := serverFixture(t, f.admin)
	expectAccess(t, f.admin, "POST", "/api/v1/sparks/"+node.ID+"/access/grants", `{"username":"creator","access_role_id":2}`, http.StatusNoContent)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var hidden model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &hidden) != nil {
		t.Fatal(response.Body)
	}

	expectAccess(t, creator, "GET", "/api/v1/servers/"+hidden.ID, "", http.StatusNotFound)

	check := func(h http.Handler, path string, start int) {
		t.Helper()

		r := request(h, "GET", path, "")

		var options struct{ Sparks []model.Spark }
		if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &options) != nil || len(options.Sparks) != 1 {
			t.Fatal(r.Body)
		}

		ranges := options.Sparks[0].PortAllocations
		if len(ranges) != 1 || ranges[0].Start != start || ranges[0].End != 25570 {
			t.Fatal("incorrect available bindings", ranges)
		}
	}
	check(creator, "/api/v1/provisioning", 25566)
	check(f.admin, "/api/v1/servers/"+hidden.ID+"/editor", 25565)
}

func TestProvisioningFleetReadsDoNotGrowPerSpark(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("fleet-creator", database.CreatorRole)
	source, _, input := serverFixture(t, f.admin)

	var server model.Server

	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	grant := func(id, subject string) {
		t.Helper()
		expectAccess(t, f.admin, "POST", "/api/v1/sparks/"+id+"/access/grants", subject, http.StatusNoContent)
	}
	direct := `{"username":"fleet-creator","access_role_id":2}`
	role := fmt.Sprintf(`{"role_id":%d,"access_role_id":2}`, database.CreatorRole)

	grant(source.ID, direct)

	var reads atomic.Int64

	count := func(*gorm.DB) { reads.Add(1) }
	if err := f.db.ORM().Callback().Query().After("gorm:query").Register("provisioning_reads", count); err != nil {
		t.Fatal(err)
	}

	if err := f.db.ORM().Callback().Row().After("gorm:row").Register("provisioning_reads", count); err != nil {
		t.Fatal(err)
	}

	list := func(h http.Handler) ([]model.Spark, int64) {
		t.Helper()

		before := reads.Load()
		resp := request(h, "GET", "/api/v1/provisioning", "")

		var options struct{ Sparks []model.Spark }
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &options) != nil {
			t.Fatal(resp.Code, resp.Body)
		}

		return options.Sparks, reads.Load() - before
	}
	_, baseline := list(creator)

	add := func(name string, disabled bool) string {
		t.Helper()

		body := fmt.Sprintf(`{"name":%q,"disabled":%t,"port_allocations":[{"bind_ip":"0.0.0.0","start":25565,"end":25570,"protocol":"tcp"}]}`, name, disabled)
		resp := request(f.admin, "POST", "/api/v1/sparks", body)

		var spark model.Spark
		if resp.Code != http.StatusCreated || json.Unmarshal(resp.Body.Bytes(), &spark) != nil {
			t.Fatal(resp.Code, resp.Body)
		}

		return spark.ID
	}
	target := add("Role-granted target", false)
	grant(target, role)
	grant(target, direct) // Matching both grants must not duplicate the target.
	add("Ungranted", false)
	grant(add("Disabled", true), role)

	hold := model.TransferJobData{SourcePorts: input.Ports, TargetPorts: []model.ServerPort{{BindIP: "127.0.0.1", HostPort: 25570, ContainerPort: 25565, Protocol: model.NetworkTCP}}}

	data, err := json.Marshal(hold)
	if err != nil {
		t.Fatal(err)
	}

	if err := f.db.ORM().Create(&database.ServerJob{ID: "transfer", Type: model.JobTransfer, SourceServerID: server.ID, TargetServerID: server.ID, SourceSparkID: source.ID, TargetSparkID: target, Status: model.JobPending, Step: model.JobPreparing, Data: string(data)}).Error; err != nil {
		t.Fatal(err)
	}

	nodes, expanded := list(creator)
	if expanded > baseline || len(nodes) != 2 || nodes[0].ID != source.ID || nodes[1].ID != target {
		t.Fatalf("unexpected visible fleet or read growth: %v, %d vs %d reads", nodes, expanded, baseline)
	}

	wantRanges := [][2]int{{25566, 25570}, {25565, 25569}}

	for i, n := range nodes {
		ports := n.PortAllocations
		if len(n.ConfiguredPortAllocations) != 0 || len(ports) != 1 || [2]int{ports[0].Start, ports[0].End} != wantRanges[i] {
			t.Fatal("incorrect port projection for creator", n)
		}
	}

	nodes, _ = list(f.admin)
	if len(nodes) != 3 || len(nodes[0].ConfiguredPortAllocations) != 1 || nodes[0].ConfiguredPortAllocations[0].Start != 25565 {
		t.Fatal("admin lost a destination or configured port range", nodes)
	}
}

func TestAccessUserChoicesRespectResourcePermissions(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("picker-owner", database.CreatorRole)
	target, _ := f.user("picker-target", database.UserRole)
	disabled, _ := f.user("picker-disabled", database.UserRole)
	deleted, _ := f.user("picker-deleted", database.UserRole)
	_, outsider := f.user("picker-outsider", database.UserRole)
	expectAccess(t, f.admin, "PUT", fmt.Sprintf("/api/v1/users/%d", target.ID), `{"role_id":3,"name":"Picker Target","email":"private@example.com"}`, http.StatusOK)
	expectAccess(t, f.admin, "PUT", fmt.Sprintf("/api/v1/users/%d", disabled.ID), `{"role_id":3,"disabled":true}`, http.StatusOK)
	expectAccess(t, f.admin, "DELETE", fmt.Sprintf("/api/v1/users/%d", deleted.ID), "", http.StatusNoContent)
	node, _, input := serverFixture(t, f.admin)

	expectAccess(t, f.admin, "POST", "/api/v1/sparks/"+node.ID+"/access/grants", `{"username":"picker-owner","access_role_id":2}`, http.StatusNoContent)

	response := request(creator, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	for _, check := range []struct {
		name     string
		handler  http.Handler
		endpoint string
	}{
		{"spark-create", f.admin, "/api/v1/sparks/access-options"},
		{"spark-edit", f.admin, "/api/v1/sparks/" + node.ID + "/access"},
		{"server-create", creator, "/api/v1/provisioning/access"},
		{"server-edit", creator, "/api/v1/servers/" + server.ID + "/access"},
	} {
		t.Run(check.name, func(t *testing.T) {
			response := request(check.handler, "GET", check.endpoint, "")
			if response.Code != http.StatusOK {
				t.Fatal(response.Code, response.Body)
			}

			var body struct {
				Users []map[string]json.RawMessage `json:"subject_users"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}

			found := false

			for _, user := range body.Users {
				if len(user) != 3 || user["id"] == nil || user["name"] == nil || user["username"] == nil {
					t.Fatal("user choices exposed unrelated account fields", user)
				}

				var username string
				if err := json.Unmarshal(user["username"], &username); err != nil {
					t.Fatal(err)
				}

				if username == disabled.Username || username == deleted.Username || username == "admin" {
					t.Fatal("unassignable account offered", username)
				}

				found = found || username == target.Username
			}

			if !found {
				t.Fatal("eligible user missing from choices", response.Body)
			}
		})
	}

	expectAccess(t, creator, "GET", "/api/v1/users", "", http.StatusForbidden)
	expectAccess(t, outsider, "GET", "/api/v1/sparks/access-options", "", http.StatusForbidden)
	expectAccess(t, outsider, "GET", "/api/v1/servers/"+server.ID+"/access", "", http.StatusNotFound)
}
