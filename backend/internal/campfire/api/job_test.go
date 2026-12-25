package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func TestSharedJobHistoryFiltersBeforePaginationAndHidesPrivateData(t *testing.T) {
	f := newAccessFixture(t)
	owner, regular := f.user("job-owner", database.CreatorRole)
	_, outsider := f.user("job-outsider", database.CreatorRole)
	spark, _, input := serverFixture(t, f.admin)

	body, err := json.Marshal(struct {
		model.ServerConfiguration
		OwnerUserID int64 `json:"owner_user_id"`
	}{input, owner.ID})
	if err != nil {
		t.Fatal(err)
	}

	created := request(f.admin, "POST", "/api/v1/servers", string(body))

	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	jobs := make([]database.ServerJob, 0, 61)
	for index := 0; index < 60; index++ {
		jobs = append(jobs, database.ServerJob{ID: fmt.Sprintf("transfer-%03d", index), Type: model.JobTransfer, SourceServerID: server.ID, TargetServerID: server.ID, SourceSparkID: spark.ID, TargetSparkID: spark.ID, Data: `{"source_ports":[],"target_ports":[]}`, Status: model.JobCompleted, Step: model.JobCleanup, Attempt: 1, CreatedAt: int64(100 + index), Digest: "private-archive-digest"})
	}

	jobs = append(jobs, database.ServerJob{ID: "historical-copy", Type: model.JobCopy, SourceServerID: server.ID, TargetServerID: "deleted-copy", SourceSparkID: spark.ID, TargetSparkID: spark.ID, Data: `{}`, Status: model.JobCancelled, Step: model.JobPreparing, Attempt: 1, CreatedAt: 1})
	if err := f.db.ORM().Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}

	path := "/api/v1/servers/" + server.ID + "/jobs"
	response := request(regular, "GET", path, "")

	var page struct {
		Items      []database.ServerJob `json:"items"`
		Pagination pagination.Metadata  `json:"pagination"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != "historical-copy" || page.Pagination.TotalItems != 1 || page.Pagination.TotalPages != 1 {
		t.Fatal("permissions were applied after pagination", response.Code, response.Body)
	}

	expectAccess(t, outsider, "GET", path, "", http.StatusNotFound)
	expectAccess(t, regular, "POST", "/api/v1/jobs/transfer-000/retry", "{}", http.StatusNotFound)
	expectAccess(t, f.admin, "GET", path+"?before=invalid", "", http.StatusBadRequest)

	response = request(f.admin, "GET", path, "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 20 || page.Pagination.PageSize != 20 || page.Pagination.TotalItems != 61 || page.Pagination.TotalPages != 4 {
		t.Fatal("first history page is invalid", response.Code, response.Body)
	}

	for _, private := range []string{"private-archive-digest", "source_ports", "target_ports", "attempt", "data"} {
		if strings.Contains(response.Body.String(), `"`+private+`"`) {
			t.Fatal("job history exposed private data", private)
		}
	}

	seen := make(map[string]bool, 61)
	for _, job := range page.Items {
		seen[job.ID] = true
	}

	response = request(f.admin, "GET", path+"?page=2", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 20 || page.Pagination.Page != 2 {
		t.Fatal("second history page is invalid", response.Code, response.Body)
	}

	for _, job := range page.Items {
		if seen[job.ID] {
			t.Fatal("history cursor repeated a job", job.ID)
		}
	}
}

func TestPlatformJobHistoryRequiresAdminAndFiltersAcrossServers(t *testing.T) {
	f := newAccessFixture(t)
	_, regular := f.user("jobs-regular", database.CreatorRole)
	expectAccess(t, regular, "GET", "/api/v1/jobs", "", http.StatusForbidden)
	_, secret := createTestAPIToken(t, f.admin, `["audit.view"]`)
	expectAccess(t, bearerAPI(f.panel, secret), "GET", "/api/v1/jobs", "", http.StatusForbidden)

	jobs := make([]database.ServerJob, 0, 71)

	for index := 0; index < 70; index++ {
		kind := model.JobCopy
		if index%2 == 0 {
			kind = model.JobTransfer
		}

		jobs = append(jobs, database.ServerJob{ID: fmt.Sprintf("history-%03d", index), Type: kind, SourceServerID: fmt.Sprintf("deleted-source-%d", index), TargetServerID: fmt.Sprintf("deleted-target-%d", index), SourceSparkID: "deleted-source-spark", TargetSparkID: "deleted-target-spark", Status: model.JobCompleted, Step: model.JobCleanup, Attempt: 1, CreatedAt: int64(100 + index), Digest: "private-digest"})
	}

	jobs = append(jobs, database.ServerJob{ID: "old-pending", Type: model.JobTransfer, SourceServerID: "queued-server", TargetServerID: "queued-server", SourceSparkID: "source-spark", TargetSparkID: "target-spark", Status: model.JobPending, Step: model.JobPreparing, Attempt: 1, CreatedAt: 1})
	if err := f.db.ORM().Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}

	var page struct {
		Items []struct {
			database.ServerJob
			SourceName string `json:"source_name"`
		} `json:"items"`
		Pagination pagination.Metadata `json:"pagination"`
	}

	response := request(f.admin, "GET", "/api/v1/jobs", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 20 || page.Pagination.PageSize != 20 || page.Pagination.TotalItems != 71 || page.Pagination.TotalPages != 4 {
		t.Fatal("platform history did not paginate across servers", response.Code, response.Body)
	}

	if page.Items[0].SourceName != page.Items[0].SourceServerID || strings.Contains(response.Body.String(), "private-digest") {
		t.Fatal("deleted endpoint history was lost or exposed private data", response.Body)
	}

	response = request(f.admin, "GET", "/api/v1/jobs?page=2", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 20 || page.Pagination.Page != 2 {
		t.Fatal("platform history lost older jobs", response.Code, response.Body)
	}

	response = request(f.admin, "GET", "/api/v1/jobs?status=pending&type=transfer", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != "old-pending" || page.Pagination.TotalItems != 1 || page.Pagination.TotalPages != 1 {
		t.Fatal("platform filters were applied after pagination", response.Code, response.Body)
	}

	response = request(f.admin, "GET", "/api/v1/jobs?status=completed&type=copy", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 20 || page.Pagination.TotalItems != 35 {
		t.Fatal("combined filters returned unrelated workflows", response.Code, response.Body)
	}

	for _, size := range []int{50, 100} {
		response = request(f.admin, "GET", fmt.Sprintf("/api/v1/jobs?status=completed&type=copy&page_size=%d", size), "")
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 35 || page.Pagination.PageSize != size || page.Pagination.TotalPages != 1 {
			t.Fatal("custom page size lost filtered jobs", size, response.Code, response.Body)
		}
	}

	for _, query := range []string{"type=unknown", "status=unknown", "before=invalid"} {
		expectAccess(t, f.admin, "GET", "/api/v1/jobs?"+query, "", http.StatusBadRequest)
	}
}

func TestCopyJobPermissionLookupFailure(t *testing.T) {
	f := newAccessFixture(t)
	user, owner := f.seededRegularUser(t, "copy-owner")
	_, outsider := f.seededRegularUser(t, "copy-outsider")
	spark, _, input := serverFixture(t, f.admin)
	resp := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var source model.Server
	if resp.Code != http.StatusCreated || json.Unmarshal(resp.Body.Bytes(), &source) != nil {
		t.Fatal(resp.Code, resp.Body)
	}

	path := "/api/v1/servers/" + source.ID
	expectAccess(t, f.admin, "PUT", path+"/owner", fmt.Sprintf(`{"user_id":%d}`, user.ID), http.StatusOK)

	job := database.ServerJob{ID: "copy", Type: model.JobCopy, Status: model.JobFailed, Step: model.JobCopying,
		SourceServerID: source.ID, TargetServerID: "deleted-copy", SourceSparkID: spark.ID, TargetSparkID: spark.ID}
	if err := f.db.ORM().Create(&job).Error; err != nil {
		t.Fatal(err)
	}

	// Let the route authorize the source, then fail the selected job permission lookup.
	var loaded bool

	failID := job.SourceServerID

	if err := f.db.ORM().Callback().Query().After("gorm:query").Register("test:copy-permissions", func(tx *gorm.DB) {
		if tx.Statement.Table == "server_jobs" {
			loaded = true
		}

		if loaded && tx.Statement.Table == "users" && slices.Contains(tx.Statement.Vars, any(failID)) {
			loaded = false

			_ = tx.AddError(errors.New("server permissions unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}

	for _, endpoint := range []string{"jobs", "activity/job:copy"} {
		t.Run(endpoint, func(t *testing.T) {
			expectAccess(t, owner, "GET", path+"/"+endpoint, "", http.StatusInternalServerError)
		})
	}

	const retry = "/api/v1/jobs/copy/retry"

	t.Run("retry", func(t *testing.T) {
		expectAccess(t, owner, "POST", retry, "{}", http.StatusInternalServerError)
	})

	// Only a caller without source visibility needs the target to establish visibility.
	failID = job.TargetServerID

	expectAccess(t, owner, "GET", path+"/jobs", "", http.StatusOK)
	expectAccess(t, owner, "POST", retry, "{}", http.StatusForbidden)
	expectAccess(t, outsider, "POST", retry, "{}", http.StatusInternalServerError)
}

func TestCopyJobAccessFollowsLiveGrantsOnBothServers(t *testing.T) {
	f := newAccessFixture(t)
	user, member := f.user("copy-member", database.CreatorRole)
	spark, _, input := serverFixture(t, f.admin)
	create := func() string {
		t.Helper()
		resp := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

		var server model.Server
		if resp.Code != http.StatusCreated || json.Unmarshal(resp.Body.Bytes(), &server) != nil {
			t.Fatal(resp.Code, resp.Body)
		}

		return server.ID
	}
	source := create()
	input.Name, input.Ports[0].HostPort = "Copy", 25566
	target := create()

	job := database.ServerJob{ID: "copy", Type: model.JobCopy, Status: model.JobFailed, Step: model.JobCopying,
		SourceServerID: source, TargetServerID: target, SourceSparkID: spark.ID, TargetSparkID: spark.ID}
	if err := f.db.ORM().Create(&job).Error; err != nil {
		t.Fatal(err)
	}

	access := f.auth.Access()

	role, err := access.SaveRole(t.Context(), 0, "Copy manager", model.RoleScopeServer, []model.PermissionID{"server.configure", "server.files.read"})
	if err != nil {
		t.Fatal(err)
	}

	grant := func(id string, roleID int64) {
		t.Helper()
		expectAccess(t, f.admin, "POST", "/api/v1/servers/"+id+"/members", fmt.Sprintf(`{"username":%q,"role_id":%d}`, user.Username, roleID), http.StatusOK)
	}
	check := func(handler http.Handler, id string, manage bool) {
		t.Helper()

		type actions struct {
			ID     string `json:"id"`
			Retry  bool   `json:"can_retry"`
			Cancel bool   `json:"can_cancel"`
		}

		want := actions{job.ID, manage, manage}
		path := "/api/v1/servers/" + id
		resp := request(handler, "GET", path+"/jobs", "")

		var page pagination.Page[actions]
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0] != want {
			t.Fatal("history", id, resp.Code, resp.Body)
		}

		resp = request(handler, "GET", path+"/activity/job:copy", "")

		var details struct {
			Job actions `json:"job"`
		}
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &details) != nil || details.Job != want {
			t.Fatal("activity", id, resp.Code, resp.Body)
		}
	}

	const retry, cancel = "/api/v1/jobs/copy/retry", "/api/v1/jobs/copy/cancel"
	expectAccess(t, member, "POST", retry, "{}", http.StatusNotFound)

	if err := access.SetSparkRoles(t.Context(), spark.ID, []int64{database.CreatorRole}); err != nil {
		t.Fatal(err)
	}

	grant(source, role.ID)
	grant(target, database.OperatorRole)
	check(member, source, false)
	expectAccess(t, member, "GET", "/api/v1/servers/"+target+"/activity/job:copy", "", http.StatusNotFound)
	expectAccess(t, member, "POST", retry, "{}", http.StatusForbidden)
	grant(target, role.ID)
	check(member, source, true)
	grant(source, database.OperatorRole)
	expectAccess(t, member, "POST", cancel, "{}", http.StatusForbidden)
	check(member, target, false)

	grant(source, role.ID)
	check(member, target, true)

	if err := access.SetSparkRoles(t.Context(), spark.ID, nil); err != nil {
		t.Fatal(err)
	}

	expectAccess(t, member, "POST", retry, "{}", http.StatusForbidden)
	check(member, target, false)

	for _, scopes := range []string{`["server.view","server.configure","servers.create"]`, `["server.view","server.configure","server.files.read"]`} {
		_, token := createTestAPIToken(t, f.admin, scopes)
		limited := bearerAPI(f.panel, token)
		check(limited, source, false)
		expectAccess(t, limited, "POST", cancel, "{}", http.StatusForbidden)
	}

	if err := access.SetSparkRoles(t.Context(), spark.ID, []int64{database.CreatorRole}); err != nil {
		t.Fatal(err)
	}

	expectAccess(t, member, "POST", retry, "{}", http.StatusAccepted)
	expectAccess(t, member, "POST", retry, "{}", http.StatusForbidden)
	expectAccess(t, member, "POST", cancel, "{}", http.StatusAccepted)
	expectAccess(t, member, "POST", cancel, "{}", http.StatusForbidden)
	grant(source, database.OperatorRole)
	grant(target, database.OperatorRole)
	expectAccess(t, member, "POST", cancel, "{}", http.StatusNotFound)
}

func TestTransferJobRequiresBothPlatformGrants(t *testing.T) {
	f := newAccessFixture(t)

	job := database.ServerJob{ID: "transfer", Type: model.JobTransfer, SourceServerID: "server", TargetServerID: "server", Status: model.JobFailed, Step: model.JobCopying}
	if err := f.db.ORM().Create(&job).Error; err != nil {
		t.Fatal(err)
	}

	const server = "/api/v1/servers/server"

	for _, scopes := range []string{`["server.view","sparks.manage"]`, `["server.view","servers.manage_all"]`} {
		_, token := createTestAPIToken(t, f.admin, scopes)
		limited := bearerAPI(f.panel, token)
		expectAccess(t, limited, "POST", server+"/transfers", "{}", http.StatusForbidden)
		expectAccess(t, limited, "GET", server+"/activity/job:transfer", "", http.StatusNotFound)
		expectAccess(t, limited, "POST", "/api/v1/jobs/transfer/retry", "{}", http.StatusNotFound)
	}

	_, token := createTestAPIToken(t, f.admin, `["server.view","sparks.manage","servers.manage_all"]`)
	manager := bearerAPI(f.panel, token)
	expectAccess(t, manager, "GET", "/api/v1/jobs", "", http.StatusForbidden)
	expectAccess(t, manager, "GET", server+"/activity/job:transfer", "", http.StatusOK)
	expectAccess(t, manager, "POST", server+"/transfers", "{}", http.StatusServiceUnavailable)
	expectAccess(t, manager, "POST", "/api/v1/jobs/transfer/retry", "{}", http.StatusAccepted)
}

func TestManageRetainedJobWithoutDeployment(t *testing.T) {
	db, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	job := database.ServerJob{ID: "transfer", Type: model.JobTransfer, Status: model.JobFailed, Step: model.JobCopying, SourceServerID: "server", TargetServerID: "server", SourceSparkID: "source", TargetSparkID: "target", Attempt: 1}
	if err := db.ORM().Create(&job).Error; err != nil {
		t.Fatal(err)
	}

	admin := authenticatedTestAPI(t, db, api.New(nil, nil, nil))

	const path = "/api/v1/jobs"
	expectAccess(t, admin, "GET", path, "", http.StatusServiceUnavailable)
	expectAccess(t, admin, "POST", path+"/transfer/retry", "{}", http.StatusServiceUnavailable)
	expectAccess(t, admin, "POST", path+"/transfer/cancel", "{}", http.StatusServiceUnavailable)

	admin = authenticatedTestAPI(t, db, api.New(nil, nil, nil).WithJobs(repository.NewJobRepository(db.ORM())))
	history := request(admin, "GET", path+"?status=failed", "")

	var page pagination.Page[database.ServerJob]
	if history.Code != http.StatusOK || json.Unmarshal(history.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != job.ID {
		t.Fatal(history.Code, history.Body)
	}

	for _, change := range []struct {
		action string
		status model.JobStatus
	}{
		{"retry", model.JobRunning},
		{"cancel", model.JobCancelling},
	} {
		response := request(admin, "POST", path+"/transfer/"+change.action, "{}")

		var progress struct {
			ID      string          `json:"id"`
			Status  model.JobStatus `json:"status"`
			Waiting []string        `json:"waiting_for_sparks"`
		}
		if response.Code != http.StatusAccepted || json.Unmarshal(response.Body.Bytes(), &progress) != nil || progress.ID != job.ID || progress.Status != change.status || progress.Waiting == nil || len(progress.Waiting) != 0 {
			t.Fatal(change.action, response.Code, response.Body)
		}
	}
}

func TestTransferCutoverAndCleanupPermitRecoveryButNotCancellation(t *testing.T) {
	for _, tc := range []struct {
		status model.JobStatus
		step   model.JobStep
	}{
		{model.JobFailed, model.JobCommitting},
		{model.JobFailed, model.JobCleanup},
		{model.JobPending, model.JobCommitting},
	} {
		t.Run(string(tc.status)+"/"+string(tc.step), func(t *testing.T) {
			f := newAccessFixture(t)
			store := repository.NewJobRepository(f.db.ORM())

			job := database.ServerJob{ID: string(tc.status) + "-" + string(tc.step), Type: model.JobTransfer, SourceServerID: "server", TargetServerID: "server", Status: tc.status, Step: tc.step}
			if err := f.db.ORM().Create(&job).Error; err != nil {
				t.Fatal(err)
			}

			resp := request(f.admin, "GET", "/api/v1/jobs?status="+string(tc.status), "")

			var page struct {
				Items []struct {
					ID     string `json:"id"`
					Retry  bool   `json:"can_retry"`
					Cancel bool   `json:"can_cancel"`
				} `json:"items"`
			}

			wantRetry := tc.status == model.JobFailed
			if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != job.ID || page.Items[0].Cancel || page.Items[0].Retry != wantRetry {
				t.Fatalf("unexpected history actions: %d %s", resp.Code, resp.Body)
			}

			if err := store.Change(t.Context(), job.ID, true); !errors.Is(err, repository.ErrJobState) {
				t.Fatalf("cancel at %s: %v", tc.step, err)
			}

			if wantRetry {
				expectAccess(t, f.admin, "POST", "/api/v1/jobs/"+job.ID+"/retry", "{}", http.StatusAccepted)
			} else if err := store.Change(t.Context(), job.ID, false); !errors.Is(err, repository.ErrJobState) {
				t.Fatalf("retry of pending job: %v", err)
			}

			got, err := store.Get(t.Context(), job.ID)
			if err != nil || got.Step != tc.step || (wantRetry && got.Status != model.JobRunning) || (!wantRetry && got.Status != tc.status) {
				t.Fatalf("checkpoint after action: %+v, %v", got, err)
			}
		})
	}
}
