package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
)

type delayedImportResponse struct{ http.ResponseWriter }

func (w delayedImportResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w delayedImportResponse) WriteHeader(status int) {
	time.Sleep(100 * time.Millisecond)
	w.ResponseWriter.WriteHeader(status)
}

func importTarget(t *testing.T, f *accessFixture) (string, []byte) {
	t.Helper()
	_, ember, configuration := serverFixture(t, f.admin)
	configuration.Variables = map[string]string{"SECONDS": "3600"}
	manifest := backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: model.NewBackupDefinition(model.Server{ServerConfiguration: configuration}, ember)}}

	metadata, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	archive, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, configuration))

	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	return server.ID, archive
}

func TestBackupImportExtendsHTTPDeadlineAndRetainsPublicationReceipt(t *testing.T) {
	f := newAccessFixture(t)
	id, archive := importTarget(t, f)
	token := stagePortableBackup(t, f.admin, id, archive)
	f.runtime.files = func(q model.FileRequest) (model.FileResult, error) {
		return model.FileResult{ServerID: q.ServerID, UploadID: "upload", Path: q.Path, Entries: []model.FileEntry{}}, nil
	}
	host := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.admin.ServeHTTP(delayedImportResponse{w}, r)
	}))
	host.Config.WriteTimeout = 25 * time.Millisecond
	host.Start()
	t.Cleanup(host.Close)

	for _, path := range []string{
		"/api/v1/backup-imports/" + token + "/inspect",
		"/api/v1/servers/" + id + "/backup-imports/" + token,
		"/api/v1/servers/" + id + "/backup-imports/" + token,
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, host.URL+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Content-Type", "application/json")

		response, err := host.Client().Do(req)
		if err != nil {
			t.Fatal("import inherited the short HTTP deadline", err)
		}

		body, readErr := io.ReadAll(response.Body)

		_ = response.Body.Close()
		if readErr != nil || response.StatusCode >= http.StatusBadRequest {
			t.Fatal(response.StatusCode, string(body), readErr)
		}
	}
}

type revokingChunkBody struct {
	io.Reader
	revoke func()
}

func (b *revokingChunkBody) Read(p []byte) (int, error) {
	if b.revoke != nil {
		b.revoke()
		b.revoke = nil
	}

	return b.Reader.Read(p)
}

func TestBackupImportRefreshesAccessAfterReadingChunk(t *testing.T) {
	f := newAccessFixture(t)
	credential, secret := createTestAPIToken(t, f.admin, `["*"]`)
	response := request(f.admin, "POST", "/api/v1/backup-imports", `{"size":2}`)

	var begun struct{ Token string }
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &begun) != nil || begun.Token == "" {
		t.Fatal(response.Code, response.Body)
	}

	path := "/api/v1/backup-imports/" + begun.Token
	defer request(f.admin, "DELETE", path, "")

	expectAccess(t, f.admin, "POST", path+"/chunks", `{"data":"YQ=="}`, http.StatusOK)

	// Withdraw the credential after middleware authentication, during decoding.
	const chunk = `{"offset":1,"data":"Yg=="}`

	body := &revokingChunkBody{Reader: strings.NewReader(chunk), revoke: func() {
		expectAccess(t, f.admin, "DELETE", fmt.Sprintf("/api/v1/tokens/%d", credential.ID), "", http.StatusNoContent)
	}}
	req := httptest.NewRequestWithContext(t.Context(), "POST", path+"/chunks", body)
	req.Header.Set("Content-Type", "application/json")

	result := httptest.NewRecorder()
	bearerAPI(f.panel, secret).ServeHTTP(result, req)

	if result.Code != http.StatusUnauthorized || result.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatal("expected revoked credential to reject the chunk", result.Code, result.Header(), result.Body)
	}

	expectAccess(t, f.admin, "POST", path+"/chunks", chunk, http.StatusOK)
}

func TestBackupImportRevocationCancelsDeliveryBeforeChunkOrCommit(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	id, archive := importTarget(t, f)
	token := stagePortableBackup(t, f.admin, id, archive)
	expectAccess(t, f.admin, "POST", "/api/v1/backup-imports/"+token+"/inspect", `{}`, http.StatusOK)
	path := "/api/v1/servers/" + id + "/backup-imports/" + token

	for _, revokeAfter := range []model.FileOperation{model.FileOperationBackupUploadBegin, model.FileOperationBackupUploadChunk} {
		credential, secret := createTestAPIToken(t, f.admin, `["*"]`)

		var operations []model.FileOperation

		f.runtime.files = func(q model.FileRequest) (model.FileResult, error) {
			operations = append(operations, q.Operation)
			if q.Operation == revokeAfter {
				expectAccess(t, f.admin, "DELETE", fmt.Sprintf("/api/v1/tokens/%d", credential.ID), "", http.StatusNoContent)
			}

			return model.FileResult{ServerID: q.ServerID, UploadID: "upload", Path: q.Path}, nil
		}
		response := request(bearerAPI(f.panel, secret), "POST", path, `{}`)

		want := []model.FileOperation{model.FileOperationBackupUploadBegin}
		if revokeAfter == model.FileOperationBackupUploadChunk {
			want = append(want, model.FileOperationBackupUploadChunk)
		}

		want = append(want, model.FileOperationBackupUploadCancel)
		if response.Code < http.StatusBadRequest || !slices.Equal(operations, want) {
			t.Fatal("delivery continued after revocation", revokeAfter, response.Code, operations)
		}
	}

	// A failed delivery must not consume the owner's receipt or leave either lock held.
	f.runtime.files = func(q model.FileRequest) (model.FileResult, error) {
		return model.FileResult{ServerID: q.ServerID, UploadID: "replacement", Path: q.Path}, nil
	}
	expectAccess(t, f.admin, "POST", path, `{}`, http.StatusCreated)
	assertAuditOutcome(t, f, "backup.import", audit.Succeeded, "server:"+id)
}

func TestBackupImportConcurrentPublicationAndDiscoveryRetry(t *testing.T) {
	f := newAccessFixture(t)
	id, archive := importTarget(t, f)
	stage := func() string {
		token := stagePortableBackup(t, f.admin, id, archive)
		expectAccess(t, f.admin, "POST", "/api/v1/backup-imports/"+token+"/inspect", `{}`, http.StatusOK)

		return "/api/v1/servers/" + id + "/backup-imports/" + token
	}
	first, second := stage(), stage()

	var (
		published           string
		starts, discoveries int
	)

	f.runtime.files = func(q model.FileRequest) (model.FileResult, error) {
		switch q.Operation {
		case model.FileOperationBackupUploadBegin:
			starts++
		case model.FileOperationBackupUploadCommit:
			published = q.Path
		case model.FileOperationBackupList:
			discoveries++
			if discoveries == 1 {
				// Discovery has released the delivery lock but still owns the server's backup slot.
				expectAccess(t, f.admin, "POST", second, `{}`, http.StatusConflict)
				return model.FileResult{}, model.FileProblem(model.FileBusy, io.ErrUnexpectedEOF)
			}
		}

		return model.FileResult{ServerID: q.ServerID, UploadID: "upload", Path: q.Path}, nil
	}
	expectAccess(t, f.admin, "POST", first, `{}`, http.StatusConflict)
	response := request(f.admin, "POST", first, `{}`)

	var receipt struct{ Name string }
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &receipt) != nil || published == "" || receipt.Name != published || starts != 1 || discoveries != 2 {
		t.Fatal("retry did not recover the original publication", response.Code, response.Body, published, starts, discoveries)
	}
}

func stagePortableBackup(t *testing.T, handler http.Handler, target string, data []byte) string {
	t.Helper()

	response := request(handler, "POST", "/api/v1/backup-imports", fmt.Sprintf(`{"server_id":%q,"size":%d}`, target, len(data)))

	var begun struct {
		Token string `json:"token"`
	}
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &begun) != nil || begun.Token == "" {
		t.Fatal(response.Code, response.Body)
	}

	t.Cleanup(func() { request(handler, "DELETE", "/api/v1/backup-imports/"+begun.Token, "") })

	body, err := json.Marshal(struct {
		Offset int64  `json:"offset"`
		Data   []byte `json:"data"`
	}{Data: data})
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, handler, "POST", "/api/v1/backup-imports/"+begun.Token+"/chunks", string(body), http.StatusOK)

	return begun.Token
}

func TestPortableBackupPreviewAndCreationPreserveHiddenValues(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("backup-creator", database.CreatorRole)
	_, other := f.user("backup-other", database.CreatorRole)
	spark, ember, configuration := serverFixture(t, f.admin)
	ember.Variables = append(ember.Variables, model.Variable{Name: "TOKEN", Default: "default-token", Hidden: true, Editable: true})

	encoded, err := json.Marshal(ember)
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, f.admin, "PUT", "/api/v1/embers/"+ember.ID, string(encoded), http.StatusCreated)
	expectAccess(t, f.admin, "PUT", "/api/v1/sparks/"+spark.ID+"/roles", `{"role_ids":[2]}`, http.StatusOK)

	configuration.Variables = map[string]string{"SECONDS": "3600", "TOKEN": "preserved-secret"}
	manifest := backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: model.NewBackupDefinition(model.Server{ServerConfiguration: configuration}, ember)}}

	metadata, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	archive, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata), "world.dat": "saved world"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	token := stagePortableBackup(t, f.admin, "", archive)
	expectAccess(t, other, "POST", "/api/v1/backup-imports/"+token+"/inspect", `{}`, http.StatusNotFound)

	response := request(f.admin, "POST", "/api/v1/backup-imports/"+token+"/inspect", `{}`)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "preserved-secret") || strings.Contains(response.Body.String(), "default-token") || strings.Contains(response.Body.String(), `"TOKEN"`) {
		t.Fatal("preview failed or exposed hidden values", response.Code, response.Body)
	}

	configuration.Variables = map[string]string{}

	input, err := json.Marshal(struct {
		model.ServerConfiguration
		BackupToken string `json:"backup_token"`
	}{configuration, token})
	if err != nil {
		t.Fatal(err)
	}

	response = request(f.admin, "POST", "/api/v1/servers", string(input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	if strings.Contains(response.Body.String(), "preserved-secret") {
		t.Fatal("server response exposed hidden values")
	}

	f.runtime.configure = func(deployment model.Deployment) {
		if deployment.Configuration.Variables["TOKEN"] != "preserved-secret" {
			t.Error("hidden value not restored")
		}
	}

	expectAccess(t, f.admin, "POST", "/api/v1/servers/"+server.ID+"/configuration", `{}`, http.StatusOK)
	response = request(f.admin, "POST", "/api/v1/servers", string(input))

	var repeated model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &repeated) != nil || repeated.ID != server.ID {
		t.Fatal("retry created a duplicate", response.Code, response.Body)
	}

	expectAccess(t, creator, "POST", "/api/v1/backup-imports", `{"server_id":"unassigned","size":100}`, http.StatusForbidden)
	forged := stagePortableBackup(t, creator, "", archive)
	expectAccess(t, creator, "POST", "/api/v1/backup-imports/"+forged+"/inspect", `{}`, http.StatusBadRequest)
	expectAccess(t, creator, "POST", "/api/v1/servers", strings.Replace(string(input), token, forged, 1), http.StatusForbidden)
	expectAccess(t, creator, "DELETE", "/api/v1/backup-imports/"+forged, "", http.StatusNoContent)

	manifest.Definition.Configuration.Variables["TOKEN"] = "default-token"

	metadata, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	defaultArchive, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	approved := stagePortableBackup(t, creator, "", defaultArchive)
	expectAccess(t, creator, "POST", "/api/v1/backup-imports/"+approved+"/inspect", `{}`, http.StatusOK)

	configuration.Name = "Creator restored server"
	configuration.Ports[0].HostPort = 25566

	creatorInput, err := json.Marshal(struct {
		model.ServerConfiguration
		BackupToken string `json:"backup_token"`
	}{configuration, approved})
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, creator, "POST", "/api/v1/servers", string(creatorInput), http.StatusCreated)

	manifest.Definition.Ember.Name = "Unknown definition"

	metadata, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	archive, err = devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	unknown := stagePortableBackup(t, creator, "", archive)
	expectAccess(t, creator, "POST", "/api/v1/backup-imports/"+unknown+"/inspect", `{}`, http.StatusBadRequest)
}
