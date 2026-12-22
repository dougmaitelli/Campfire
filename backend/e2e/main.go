//go:build e2e && !production

// Standalone browser-test harness. The real API and repositories use disposable
// databases; only the Spark transport is simulated. Never compiled into releases.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"campfire/internal/campfire/app"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/service"
	"campfire/internal/campfire/service/integrations/discord"
	"campfire/internal/campfire/themes"
	"campfire/internal/campfire/webui"
	"campfire/internal/devfixture"
	integrationfixture "campfire/internal/devfixture/integrations"
	"campfire/internal/devspark"
)

var fixed = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

const (
	listen = "127.0.0.1:8099"
	origin = "http://" + listen
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

type generation struct {
	dir      string
	ctx      context.Context
	retiring context.Context
	drain    context.CancelFunc
	cancel   context.CancelFunc
	requests sync.WaitGroup
	db       *database.Database
	remote   *devspark.Runtime
	panel    *app.Services
	handler  http.Handler
	seeded   map[string]seedAccount
}

type seedAccount struct {
	ID                int64
	Username          string
	CredentialVersion int64
}

type retainedSession struct {
	database.UserSession
	Username string
}

// Stop admission before calling retire. Console streams and workers must exit
// before we snapshot the sessions or close their database.
func (g *generation) retire(ctx context.Context, keepSession bool) ([]retainedSession, error) {
	g.drain()
	// Give admitted operations a chance to finish before cancelling the world.
	// One timer bounds the whole generation, even for a late-starting handler.
	grace := time.AfterFunc(5*time.Second, g.cancel)
	g.requests.Wait()
	grace.Stop()
	g.cancel()

	if g.panel != nil {
		g.panel.Integrations.Close()
		g.panel.Plugins.Close()
		g.panel.Jobs.Close()
		g.panel.Deployment.History.Close()
		g.panel.Statuses.Close()
	}

	if g.remote != nil {
		g.remote.Close()
	}

	var (
		sessions []retainedSession
		err      error
	)
	if keepSession {
		err = g.db.ORM().WithContext(ctx).Model(&database.UserSession{}).
			Select("user_sessions.*, users.username").
			Joins("JOIN users ON users.id = user_sessions.user_id AND users.credential_version = user_sessions.credential_version").
			Where("users.deleted_at IS NULL AND NOT users.disabled").Scan(&sessions).Error
		// Do not let a renamed or newly created account claim a fixture identity.
		sessions = slices.DeleteFunc(sessions, func(s retainedSession) bool {
			return g.seeded[s.Username].ID != s.UserID
		})
	}

	return sessions, errors.Join(err, g.db.Close(), devfixture.RemoveWorldDirectory(g.dir))
}

type browserRunner struct {
	ctx        context.Context
	root       string
	discord    *integrationfixture.Discord
	discordAPI *httptest.Server
	files      http.Handler

	mu      sync.Mutex // protects admission and serializes generation changes, never held by a stream
	current *generation
}

type resetProfile string

const (
	normalProfile resetProfile = "normal"
	emptyProfile  resetProfile = "empty"
	launchDemo    resetProfile = "launch"
)

func (r *browserRunner) open(profile resetProfile, sessions []retainedSession) (_ *generation, err error) {
	ctx, cancel := context.WithCancel(r.ctx)

	dir, err := os.MkdirTemp(r.root, "world-")
	if err != nil {
		cancel()
		return nil, err
	}

	db, err := database.Open(ctx, filepath.Join(dir, "panel.db"))
	if err != nil {
		cancel()
		return nil, errors.Join(err, os.RemoveAll(dir))
	}

	retiring, drain := context.WithCancel(ctx)
	g := &generation{dir: dir, ctx: ctx, retiring: retiring, drain: drain, cancel: cancel, db: db}

	defer func() {
		if err != nil {
			_, closeErr := g.retire(ctx, false)
			err = errors.Join(err, closeErr)
		}
	}()

	now := func() time.Time { return fixed }
	seed := devfixture.Seed
	if profile != normalProfile {
		seed = devfixture.SeedEmpty
	}

	opts := devspark.Options{Directory: filepath.Join(dir, "sparks")}
	var game *launchProfile

	if profile == launchDemo {
		now = time.Now
		opts.Now = now
		game = &launchProfile{announced: make(map[string]bool)}
		game.configure(&opts)
	} else {
		// Keep visible log times reproducible without tying event cursors.
		var ticks atomic.Int64

		opts.Now = func() time.Time { return fixed.Add(time.Duration(ticks.Add(1)) * time.Microsecond) }
	}

	seedTime := now()
	opts.FileTime = seedTime

	g.remote, err = devspark.Open(ctx, db.ORM(), opts)
	if err != nil {
		return nil, fmt.Errorf("open test Sparks: %w", err)
	}

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))

	token, err := auth.PrepareSetup(ctx)
	if err != nil {
		return nil, err
	}

	if _, _, err := auth.Setup(ctx, token, "admin", "Campfire-E2E-Password1!", "admin@example.test"); err != nil {
		return nil, err
	}

	fixtures, err := seed(ctx, db.ORM(), seedTime)
	if err != nil {
		return nil, fmt.Errorf("seed panel: %w", err)
	}

	if err := g.remote.SeedInventory(ctx, fixtures, seedTime); err != nil {
		return nil, fmt.Errorf("seed Spark inventory: %w", err)
	}

	if err := seedResourceSamples(ctx, db, fixtures); err != nil {
		return nil, fmt.Errorf("seed resource samples: %w", err)
	}

	// Capture seed identity before the browser can edit users. Numeric IDs
	// belong to this generation only; across profiles the key is the seed name.
	tx := db.ORM().WithContext(ctx)

	var accounts []seedAccount
	if err := tx.Model(&database.User{}).Select("id, username, credential_version").
		Where("NOT disabled").Scan(&accounts).Error; err != nil {
		return nil, err
	}

	g.seeded = make(map[string]seedAccount, len(accounts))
	for _, account := range accounts {
		g.seeded[account.Username] = account
	}

	for i := range sessions {
		s := &sessions[i]

		account, ok := g.seeded[s.Username]
		if !ok || s.CredentialVersion != account.CredentialVersion {
			continue
		}

		s.UserID = account.ID
		if err := tx.Omit("User").Create(&s.UserSession).Error; err != nil {
			return nil, err
		}
	}

	panel := app.New(db, auth, app.Options{
		Runtime:     g.remote,
		StateDir:    filepath.Join(dir, "panel"),
		PushSubject: "https://panel.example.test",
		Discord:     discord.NewClient(r.discordAPI.URL, r.discordAPI.Client()),
	})

	g.panel = panel
	if game != nil {
		game.remote = g.remote
		game.games = panel.Games
		panel.Deployment.History.Interval = time.Second
	}

	panel.Deployment.Sparks.Updates.WithFetcher(g.remote.LatestSparkVersion).Start(ctx)
	panel.Plugins.Updates.WithFetcher(g.remote.FetchPluginUpdate)
	panel.Jobs.Start(ctx)

	if err := panel.Statuses.Collect(ctx); err != nil {
		return nil, err
	}

	if game != nil {
		if err := panel.Deployment.History.Start(ctx); err != nil {
			return nil, err
		}
	}

	panel.Statuses.Start(ctx)
	panel.Integrations.Start(ctx)
	panel.Plugins.Start(ctx)

	mux := http.NewServeMux()
	viewer := r.discord.ViewerHandler()
	mux.Handle("/mock/discord", viewer)
	mux.Handle("/mock/discord/", viewer)
	mux.HandleFunc("/__test/crash", func(w http.ResponseWriter, req *http.Request) { crashFixture(db, w, req) })
	mux.HandleFunc("/__test/hold-next-install", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.Header.Get("X-Campfire-E2E") != "hold-next-install" {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		id := req.URL.Query().Get("server_id")
		if id == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		g.remote.HoldNextInstall(id)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/__test/integrations/", integrationfixture.DeliveryHandler(db.ORM()))

	publicOrigin, err := panelorigin.Parse(listen, origin)
	if err != nil {
		return nil, err
	}

	panelAPI := panel.API(publicOrigin).WithThemeCatalog(themes.LoadDirectory("config/themes")).WithClock(now).Handler()
	mux.Handle("/api/", panelAPI)
	mux.Handle("/mcp", panelAPI)
	mux.Handle("/", r.files)
	g.handler = mux

	return g, nil
}

func (r *browserRunner) reset(profile resetProfile, keepSession bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var (
		sessions []retainedSession
		err      error
	)
	if r.current != nil {
		sessions, err = r.current.retire(r.ctx, keepSession)
		r.current = nil

		if err != nil {
			return err
		}
	}

	r.discord.Reset()
	r.current, err = r.open(profile, sessions)

	return err
}

type clientConnKey struct{}

func withClientConn(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, clientConnKey{}, conn)
}

func (r *browserRunner) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/__test/reset" {
		if req.Method != http.MethodPost || req.Header.Get("X-Campfire-E2E") != "reset" {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		query, err := url.ParseQuery(req.URL.RawQuery)
		if err != nil {
			http.Error(w, "invalid reset query", http.StatusBadRequest)
			return
		}

		profile := normalProfile
		if query.Has("profile") {
			profile = resetProfile(query.Get("profile"))
			if len(query["profile"]) != 1 || (profile != normalProfile && profile != emptyProfile && profile != launchDemo) {
				http.Error(w, "unknown reset profile", http.StatusBadRequest)
				return
			}
		}
		if err := r.reset(profile, query.Get("keep_session") == "true"); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)

		return
	}

	r.mu.Lock()

	g := r.current
	if g == nil {
		r.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)

		return
	}

	g.requests.Add(1)
	r.mu.Unlock()

	defer g.requests.Done()

	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()

	lifetime := g.ctx
	if strings.HasSuffix(req.URL.Path, "/stream") {
		lifetime = g.retiring // subscriptions have no natural end
	}

	stopped := make(chan struct{})

	stop := context.AfterFunc(lifetime, func() {
		cancel()

		// This HTTP/1 server serves one request at a time per connection.
		// Close unblocks reads and writes without racing the response writer
		// or letting a handler's later deadline prolong retirement.
		conn, _ := req.Context().Value(clientConnKey{}).(net.Conn)
		_ = conn.Close()

		close(stopped)
	})
	defer func() {
		if !stop() {
			<-stopped // finish the close before net/http can reuse this connection
		}
	}()

	g.handler.ServeHTTP(w, req.WithContext(ctx))
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	root, err := os.MkdirTemp("", "campfire-e2e-")

	must(err)
	defer func() { must(devfixture.RemoveWorldDirectory(root)) }()

	discordFixture := integrationfixture.NewDiscord()

	discordAPI := httptest.NewServer(discordFixture.Handler())
	defer discordAPI.Close()

	runner := &browserRunner{
		ctx: ctx, root: root, discord: discordFixture, discordAPI: discordAPI,
		files: webui.HandlerFromFS(http.NotFoundHandler(), os.DirFS("web/dist")),
	}

	must(runner.reset(normalProfile, false))
	defer func() {
		if runner.current != nil {
			_, err := runner.current.retire(ctx, false)
			must(err)
		}
	}()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listen)
	must(err)

	var connections sync.WaitGroup

	server := &http.Server{
		Handler:           runner,
		ReadHeaderTimeout: 5 * time.Second,
		ConnContext:       withClientConn,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ConnState: func(_ net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				connections.Add(1)
			case http.StateClosed, http.StateHijacked:
				connections.Done()
			}
		},
	}

	drained := make(chan struct{})
	go func() {
		defer close(drained)

		<-ctx.Done()

		grace, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		if err := server.Shutdown(grace); err != nil {
			_ = server.Close()
		}
		// Close unblocks I/O but doesn't wait for handlers to release the panel.
		connections.Wait()
	}()

	fmt.Println("Campfire E2E listening on 127.0.0.1:8099")

	if err := server.Serve(listener); err != http.ErrServerClosed {
		must(err)
	}

	<-drained
}
