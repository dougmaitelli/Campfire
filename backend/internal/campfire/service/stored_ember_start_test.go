package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func TestStartWithStoredPrivateSavedataDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		required bool
		action   model.ServerAction
	}{
		{"start_optional", false, model.ServerActionStart},
		{"start_required", true, model.ServerActionStart},
		{"restart_optional", false, model.ServerActionRestart},
		{"restart_required", true, model.ServerActionRestart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, remote, owner := activityFixture(t)
			ctx := context.WithValue(t.Context(), actorKey{}, owner)
			d := s.deployment

			ember, err := d.Embers.Get(ctx, "ember")
			if err != nil {
				t.Fatal(err)
			}

			world := model.SavedataPath{Path: "world", Required: true}

			ember.SavedataPaths = []model.SavedataPath{{Path: "cache/.campfire-build-old/save", Required: tc.required}, world}
			if _, err := d.Embers.Replace(ctx, ember.ID, ember); !errors.Is(err, ErrInvalidEmber) {
				t.Fatalf("authoring accepted private save path: %v", err)
			}
			// Seed the declaration as stored by an older panel, bypassing today's authoring rules.
			if err := repository.NewEmberRepository(db.ORM()).Replace(ctx, ember); err != nil {
				t.Fatal(err)
			}

			_, err = d.Sync(ctx, "game")
			if tc.required {
				if !errors.Is(err, ErrInvalidServer) || remote.calls != 0 {
					t.Fatalf("required private path did not block delivery: calls=%d err=%v", remote.calls, err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			status, err := d.Action(ctx, "game", tc.action)
			if err != nil || status.Operation != tc.action {
				t.Fatalf("stored game did not %s: %+v, %v", tc.action, status, err)
			}

			server, err := d.Servers.Get(ctx, "game")
			if err != nil || server.DeploymentSyncRequired || server.EmberReviewRequired {
				t.Fatalf("game configuration not acknowledged: %+v, %v", server, err)
			}

			options, err := d.backupOptions(ctx, server.ID, model.BackupModeSavedata)
			if err != nil || !slices.Equal(options.Paths, []model.SavedataPath{world}) {
				t.Fatalf("remaining save selection: %+v, %v", options.Paths, err)
			}
		})
	}
}
