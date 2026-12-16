package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime"
)

type restoreDocker struct{ runs atomic.Int32 }

func (d *restoreDocker) Run(_ context.Context, _ io.Reader, args ...string) (string, error) {
	if args[0] == "image" && args[1] == "inspect" {
		return testRuntimeImageID, nil
	}

	if args[0] == "inspect" {
		return "no such container", errors.New("missing")
	}

	if args[0] == "run" {
		d.runs.Add(1)
	}

	return "", nil
}

func TestRestoreOnlyTokenCannotResumePartialSteamUpdate(t *testing.T) {
	f := newAccessFixture(t)
	_, ember, input := serverFixture(t, f.admin)
	resp := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if resp.Code != http.StatusCreated || json.Unmarshal(resp.Body.Bytes(), &server) != nil {
		t.Fatal(resp.Body)
	}

	ember.Installer = &model.Installer{Type: "steamcmd", AppID: 896660}

	deployment, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
	if err != nil {
		t.Fatal(err)
	}

	m := runtime.New(t.Context(), t.TempDir())
	defer m.Close()

	docker := &restoreDocker{}
	m.Docker = docker
	m.Quota = nil

	root := filepath.Join(m.Directory, server.ID)
	if err := os.MkdirAll(filepath.Join(root, "backups"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(`{"installed":false,"update_incomplete":true}`), 0600); err != nil {
		t.Fatal(err)
	}

	opts := model.BackupOptions{Mode: model.BackupModeSavedata, Paths: []model.SavedataPath{{Path: "world", Required: true}}, Definition: model.NewBackupDefinition(server, ember)}

	meta, err := json.Marshal(backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: opts})
	if err != nil {
		t.Fatal(err)
	}

	data, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(meta), "world/": "", "world/save.dat": "saved"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	name := "savedata-test.tar.gz"
	if err = os.WriteFile(filepath.Join(root, "backups", name), data, 0600); err != nil {
		t.Fatal(err)
	}

	f.runtime.execute = func(ctx context.Context, q model.RuntimeRequest) (model.RuntimeStatus, error) {
		return m.Execute(ctx, deployment, q)
	}
	_, token := createTestAPIToken(t, f.admin, `["server.view","server.backups.restore"]`)
	handler := bearerAPI(f.panel, token)
	url := "/api/v1/servers/" + server.ID + "/actions"
	expectAccess(t, handler, "POST", url, `{"action":"update"}`, http.StatusForbidden)
	expectAccess(t, handler, "POST", url, `{"action":"restore","backup":"savedata-test.tar.gz"}`, http.StatusAccepted)

	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		s, err := m.Execute(t.Context(), deployment, model.RuntimeRequest{ServerID: server.ID, Action: model.ServerActionStatus})
		if err != nil {
			t.Fatal(err)
		}

		if !s.Busy {
			if s.OperationState != model.OperationFailed || !s.UpdateIncomplete || !strings.Contains(s.Error, "retry update") || docker.runs.Load() != 0 {
				t.Fatal(s, docker.runs.Load())
			}

			return
		}

		time.Sleep(5 * time.Millisecond)
	}

	t.Fatal("restore did not finish")
}
