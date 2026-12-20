package api_test

import (
	"context"
	"net/http"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/service"
)

const testAdminPassword = "a long test administrator password A1!"

func testOrigin(t *testing.T, publicURL string) panelorigin.Origin {
	t.Helper()

	origin, err := panelorigin.Parse("127.0.0.1:8080", publicURL)
	if err != nil {
		t.Fatal(err)
	}

	return origin
}

// Existing feature tests use real authentication while focusing on their domain behavior.
func authenticatedTestAPI(t *testing.T, db *database.Database, panel *api.API) http.Handler {
	t.Helper()

	ctx := context.Background()
	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))

	setupToken, err := auth.PrepareSetup(ctx)
	if err != nil {
		t.Fatal(err)
	}

	setup, err := auth.NeedsSetup(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var session database.UserSession

	var token string

	if setup {
		session, token, err = auth.Setup(ctx, setupToken, "admin", testAdminPassword, "admin@example.test")
		if err != nil {
			t.Fatal(err)
		}
	} else {
		session, token, err = auth.Login(ctx, "admin", testAdminPassword, "")
		if err != nil {
			t.Fatal(err)
		}
	}

	handler := panel.WithAuthentication(auth, panelorigin.Origin{}).Handler()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "campfire_session", Value: token})
		r.Header.Set("X-CSRF-Token", session.CSRF)
		handler.ServeHTTP(w, r)
	})
}
