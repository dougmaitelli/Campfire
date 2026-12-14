//go:build !production

package devspark

import (
	"maps"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func openRecoveryRecord(t *testing.T, r runtimeRecord) *Runtime {
	t.Helper()
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), r.SparkID)

	if err := db.ORM().AutoMigrate(&r); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Create(&r).Error; err != nil {
		t.Fatal(err)
	}

	host, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { host.Close() })

	return host
}

func TestUpgradeInterruptedPowerConsole(t *testing.T) {
	for _, tc := range []struct {
		state model.RuntimeState
		op    model.ServerAction
	}{{model.RuntimeStateStarting, model.ServerActionStart}, {model.RuntimeStateRestarting, model.ServerActionRestart}} {
		t.Run(string(tc.state), func(t *testing.T) {
			r := newRecord("spark", deployment("spark", "game"))
			r.State, r.Operation, r.OperationID = tc.state, tc.op, "interrupted"

			r.Logs = "historical game output\n"
			if tc.state == model.RuntimeStateRestarting {
				r.Files = fileTree{"world.dat": "saved game"}
			}

			host := openRecoveryRecord(t, r)

			s := lifecycleAction(t, host, model.ServerActionStatus, "", "")
			if s.State != model.RuntimeStateStopped || s.OperationState != model.OperationInterrupted || s.Busy {
				t.Fatalf("unexpected recovery: %+v", s)
			}

			if out := lifecycleAction(t, host, model.ServerActionLogs, "", "").Logs; !strings.Contains(out, r.Logs) {
				t.Fatalf("historical console lost: %q", out)
			}

			lifecycleAction(t, host, model.ServerActionStart, "new-start", "")

			if s := awaitSuccess(t, host, "spark", "game"); s.State != model.RuntimeStateRunning {
				t.Fatalf("did not start after recovery: %+v", s)
			}
		})
	}
}

func TestImportSteamRejectsInconsistentTreeWithoutMutation(t *testing.T) {
	r := newRecord("spark", deployment("spark", "game"))
	r.Deployment.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 90}
	r.State, r.SteamBuild = model.RuntimeStateStopped, 43
	r.Files = fileTree{"profile": "saved file", "profile/nested": "nested file"}

	before := maps.Clone(r.Files)
	if err := importVolume(t.Context(), t.TempDir(), r, time.Now(), ""); err == nil {
		t.Fatal("accepted inconsistent legacy tree")
	}

	if !maps.Equal(before, r.Files) {
		t.Fatalf("failed import changed legacy source: %+v", r.Files)
	}
}

func TestUpgradeSteamManifestConflicts(t *testing.T) {
	const manifest = "steamapps/appmanifest_90.acf"
	for _, path := range []string{"steamapps", manifest, manifest + "/", manifest + "/profile/record"} {
		t.Run(path, func(t *testing.T) {
			r := newRecord("spark", deployment("spark", "game"))
			r.Deployment.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 90}
			r.State, r.SteamBuild = model.RuntimeStateStopped, 43

			r.Files = fileTree{path: "player data", "save.dat": "save data"}
			if strings.HasSuffix(path, "/") {
				r.Files[path] = ""
			}

			host := openRecoveryRecord(t, r)
			for path, want := range r.Files {
				if strings.HasSuffix(path, "/") {
					res := fileOn(t, host, "spark", model.FileOperationList, model.FileRequest{ServerID: "game", Path: manifest})
					if len(res.Entries) != 0 {
						t.Fatalf("manifest directory not preserved: %+v", res.Entries)
					}

					continue
				}

				res := fileOn(t, host, "spark", model.FileOperationRead, model.FileRequest{ServerID: "game", Path: path})
				if string(res.Data) != want {
					t.Errorf("%s: got %q, want %q", path, res.Data, want)
				}
			}
		})
	}
}
