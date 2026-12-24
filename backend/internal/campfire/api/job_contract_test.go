package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func TestPublicJobWireContract(t *testing.T) {
	db, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	server := database.Server{
		ID: "game", Name: "Game server", Variables: map[string]string{},
		Spark: database.Spark{ID: "east", Name: "East node"},
		Ember: database.Ember{ID: "ember", Name: "Game"},
	}
	if err := db.ORM().Create(&server).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Create(&database.Spark{ID: "west", Name: "West node"}).Error; err != nil {
		t.Fatal(err)
	}

	finished := int64(110)

	jobs := []database.ServerJob{
		{
			ID: "relocate", Type: model.JobTransfer, Status: model.JobRunning, Step: model.JobCopying,
			SourceServerID: "game", TargetServerID: "game", SourceSparkID: "east", TargetSparkID: "west",
			TransferredBytes: 256, TotalBytes: 1024, CreatedAt: 200, UpdatedAt: 210,
			Data: `{"target_revision":"private"}`, Attempt: 7, Digest: "private-digest",
		},
		{
			ID: "old-copy", Type: model.JobCopy, Status: model.JobCancelled, Step: model.JobPreparing,
			SourceServerID: "game", TargetServerID: "deleted-server", SourceSparkID: "east", TargetSparkID: "deleted-spark",
			CreatedAt: 100, UpdatedAt: finished, FinishedAt: &finished,
		},
	}
	if err := db.ORM().Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}

	sparks := service.NewSparkService(repository.NewSparkRepository(db.ORM()), nil)
	panel := api.New(sparks, nil, nil).WithJobs(repository.NewJobRepository(db.ORM()))
	admin := authenticatedTestAPI(t, db, panel)

	response := request(admin, "GET", "/api/v1/jobs", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	// Compare complete JSON objects, not decoded structs: extra fields, null,
	// omitted keys and empty arrays must remain distinguishable.
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile("testdata/jobs.json")
	if err != nil {
		t.Fatal(err)
	}

	var want []map[string]any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(page.Items, want) {
		t.Fatalf("job response: %s\nwant items: %s", response.Body, data)
	}
}

func TestJobStatusContract(t *testing.T) {
	data, err := os.ReadFile("testdata/job_statuses.json")
	if err != nil {
		t.Fatal(err)
	}

	var statuses []model.JobStatus
	if err := json.Unmarshal(data, &statuses); err != nil {
		t.Fatal(err)
	}

	slices.Sort(statuses)

	filters := model.JobStatuses()
	slices.Sort(filters)

	if !slices.Equal(filters, statuses) {
		t.Fatalf("job status filters %v, want %v", filters, statuses)
	}

	f := newAccessFixture(t)

	// Check the installed constraint in both directions, including DB-only values.
	var ddl string
	if err := f.db.ORM().Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'server_jobs'").Scan(&ddl).Error; err != nil {
		t.Fatal(err)
	}

	check := regexp.MustCompile(`(?i)\bstatus\s+IN\s*\(([^)]+)\)`).FindStringSubmatch(ddl)
	if check == nil {
		t.Fatalf("missing job status constraint in %s", ddl)
	}

	values := strings.Split(check[1], ",")
	allowed := make([]model.JobStatus, len(values))

	for i, value := range values {
		allowed[i] = model.JobStatus(strings.Trim(value, " '	\n"))
	}

	slices.Sort(allowed)

	if !slices.Equal(allowed, statuses) {
		t.Fatalf("server_jobs.status permits %v, want %v", allowed, statuses)
	}

	for _, status := range statuses {
		job := database.ServerJob{ID: string(status), Type: model.JobCopy, Status: status, Step: model.JobPreparing}
		if err := f.db.ORM().Create(&job).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, status := range statuses {
		response := request(f.admin, "GET", "/api/v1/jobs?status="+string(status), "")

		var page pagination.Page[database.ServerJob]
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != string(status) {
			t.Errorf("status filter %q: %d %s", status, response.Code, response.Body)
		}
	}
}
