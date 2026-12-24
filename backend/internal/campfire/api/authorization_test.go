package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func TestServerAuthorizationGuards(t *testing.T) {
	db, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	server := database.Server{
		ID: "game", Name: "Game",
		Spark:     database.Spark{ID: "node", Name: "Node"},
		Ember:     database.Ember{ID: "ember", Name: "Ember"},
		Owner:     &database.User{ID: 3, Username: "owner", RoleID: database.UserRole},
		Variables: map[string]string{}, Ports: []model.ServerPort{},
	}
	if err := db.ORM().Create(&server).Error; err != nil {
		t.Fatal(err)
	}

	// An empty action must fail closed even if a malformed grant matches it.
	if err := db.ORM().Create(&database.RolePermission{RoleID: database.OwnerRole, Permission: ""}).Error; err != nil {
		t.Fatal(err)
	}

	a := &API{access: service.NewAuthService(repository.NewAuthRepository(db.ORM())).Access()}
	admin := service.Principal{UserID: 1, Admin: true}
	outsider := service.Principal{UserID: 2}
	viewOnly := service.Principal{UserID: 1, Admin: true, APITokenID: 1, TokenScopes: []model.PermissionID{accessperm.ServerView}}

	for _, tc := range []struct {
		name      string
		principal service.Principal
		id        string
		action    model.PermissionID
		status    int
		wantErr   error
	}{
		{"missing", outsider, "missing", accessperm.ServerOperate, http.StatusNotFound, service.ErrServerNotFound},
		{"hidden", outsider, server.ID, accessperm.ServerOperate, http.StatusNotFound, service.ErrServerNotFound},
		{"hidden before empty", outsider, server.ID, "", http.StatusNotFound, service.ErrServerNotFound},
		{"denied", viewOnly, server.ID, accessperm.ServerOperate, http.StatusForbidden, repository.ErrAccessDenied},
		{"empty", admin, server.ID, "", http.StatusForbidden, repository.ErrAccessDenied},
		{"scoped view", viewOnly, server.ID, accessperm.ServerView, http.StatusNoContent, nil},
		{"owner", service.Principal{UserID: server.Owner.ID}, server.ID, accessperm.ServerOperate, http.StatusNoContent, nil},
		{"admin", admin, server.ID, accessperm.ServerOperate, http.StatusNoContent, nil},
		{"lookup error before empty", admin, server.ID, "", http.StatusInternalServerError, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), principalKey{}, tc.principal)
			if errors.Is(tc.wantErr, context.Canceled) {
				var cancel context.CancelFunc

				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
			r.SetPathValue("id", tc.id)

			if err := a.checkServerPermission(r, tc.action); !errors.Is(err, tc.wantErr) {
				t.Fatalf("permission check: got %v, want %v", err, tc.wantErr)
			}

			want := httptest.NewRecorder()
			if tc.wantErr != nil {
				writeError(want, tc.wantErr)
			}

			next := func(w http.ResponseWriter, _ *http.Request) {
				if tc.wantErr != nil {
					t.Fatal("denied request reached handler")
				}

				w.WriteHeader(http.StatusNoContent)
			}

			direct := func(w http.ResponseWriter, r *http.Request) {
				if a.requireServer(w, r, tc.action) {
					next(w, r)
				}
			}
			for name, guard := range map[string]http.HandlerFunc{"direct": direct, "middleware": a.serverPermission(tc.action, next)} {
				got := httptest.NewRecorder()
				guard(got, r)

				if got.Code != tc.status || got.Body.String() != want.Body.String() {
					t.Errorf("%s: got %d %q, want %d %q", name, got.Code, got.Body, tc.status, want.Body)
				}
			}
		})
	}
}
