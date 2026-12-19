//go:build !production

// Package integrations wires local external-service simulators into mock-dev.
package integrations

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"

	"campfire/internal/campfire/service/integrations/discord"
	fixture "campfire/internal/devfixture/integrations"

	"gorm.io/gorm"
)

// Discord owns the disposable provider and its local inspection routes.
type Discord struct {
	fixture *fixture.Discord
	server  *httptest.Server
}

// NewDiscord starts a private loopback API. No request can reach real Discord.
func NewDiscord() *Discord {
	provider := fixture.NewDiscord()
	return &Discord{fixture: provider, server: httptest.NewServer(provider.Handler())}
}

// BeginSession reserves a disjoint range of message IDs in the retained world
// before the panel can deliver or reconcile cards. The upper half of the
// uint64 space never overlaps a legacy fixture's signed integer IDs.
func (d *Discord) BeginSession(ctx context.Context, db *gorm.DB) error {
	tx := db.WithContext(ctx)
	if err := tx.Exec(`CREATE TABLE IF NOT EXISTS mock_discord_epoch (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		epoch INTEGER NOT NULL CHECK (epoch BETWEEN 2147483648 AND 4294967295)
	)`).Error; err != nil {
		return err
	}

	var epoch uint32
	if err := tx.Raw(`INSERT INTO mock_discord_epoch (id, epoch) VALUES (1, 2147483648)
		ON CONFLICT(id) DO UPDATE SET epoch = epoch + 1 RETURNING epoch`).Row().Scan(&epoch); err != nil {
		return err
	}

	d.fixture.SetMessageNamespace(epoch)

	return nil
}

// Client exercises the real adapter against the local provider.
func (d *Discord) Client() *discord.Client {
	return discord.NewClient(d.server.URL, d.server.Client())
}

// Close stops the private listener after the panel's integration workers stop.
func (d *Discord) Close() { d.server.Close() }

// WrapHandler mounts the viewer only in the mock executable.
func (d *Discord) WrapHandler(next http.Handler) http.Handler {
	viewer := d.fixture.ViewerHandler()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mock/discord" || strings.HasPrefix(r.URL.Path, "/mock/discord/") {
			viewer.ServeHTTP(w, r)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// LogSetup prints the viewer and its deliberately fake setup credential.
func (*Discord) LogSetup(panelURL string) {
	slog.Info("Mock Discord viewer: " + panelURL + "/mock/discord")
	slog.Info("Mock Discord bot token: " + fixture.DiscordToken)
}
