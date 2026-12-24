// Package cli provides command-line parsing and application startup.
package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/app"
	"campfire/internal/campfire/backupstorage"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/secretstore"
	"campfire/internal/campfire/service"
	"campfire/internal/campfire/service/integrations/discord"
	filesftp "campfire/internal/campfire/sftp"
	"campfire/internal/campfire/themes"
	"campfire/internal/campfire/webui"
	"campfire/internal/shared/cliutil"
)

// Run starts the admin API and the dedicated agent TLS listener.
func Run(ctx context.Context, args []string) error {
	return RunWithOptions(ctx, args, StartupOptions{})
}

// EmberUpdateFetcher optionally supplies the runtime's definition source.
type EmberUpdateFetcher interface {
	FetchEmberUpdate(context.Context, string, service.ImportOptions) (service.EmberPreview, error)
}

// PluginUpdateFetcher supplies isolated package releases in development.
type PluginUpdateFetcher interface {
	FetchPluginUpdate(context.Context, string) ([]byte, error)
}

// SparkVersionFetcher optionally supplies the runtime's available agent version.
type SparkVersionFetcher interface {
	LatestSparkVersion(context.Context) (string, error)
}

// GameIntegrationStarter connects a runtime's publishers to panel ingestion.
// The returned function must stop and join its workers before returning.
type GameIntegrationStarter interface {
	StartGameIntegrations(context.Context, *service.GameIntegrationService) func()
}

// StartupOptions supplies process-local dependencies without environment overrides.
// The regular executable always uses the zero value; alternate applications own
// their runtime construction rather than being imported by the panel.
type StartupOptions struct {
	Initialize  func(context.Context, *database.Database, *service.AuthService) (app.Runtime, error)
	Discord     *discord.Client
	WrapHandler func(http.Handler) http.Handler
}

// RunWithOptions starts the panel with explicitly supplied process-local dependencies.
func RunWithOptions(ctx context.Context, args []string, options StartupOptions) error {
	if len(args) > 0 && args[0] == "check-plugin" {
		return checkPlugin(ctx, args[1:], os.Stdout)
	}

	if len(args) > 0 && args[0] == "agent-ca" {
		return printAgentCA(args[1:], os.Stdout)
	}

	if len(args) > 0 && args[0] == "reset-2fa" {
		return resetTwoFactor(ctx, args[1:])
	}

	if len(args) > 0 && args[0] == "reset-password" {
		return resetPassword(ctx, args[1:])
	}

	cfg, err := parsePanelConfig(ctx, args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}

	if err != nil {
		return err
	}

	if cfg.version {
		return cliutil.PrintVersion("Campfire")
	}

	return startPanel(ctx, cfg, options)
}

func startPanel(ctx context.Context, cfg panelConfig, options StartupOptions) error {
	apprise, err := service.NewAppriseClient(cfg.apprise)
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()

	db, err := database.Open(ctx, cfg.dbSource)
	if err != nil {
		return err
	}

	defer func() { _ = db.Close() }()

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM())).WithMFASecrets(secretstore.Store{Directory: filepath.Join(cfg.stateDir, "auth-secrets")})

	var runtime app.Runtime

	if options.Initialize != nil {
		runtime, err = options.Initialize(ctx, db, auth)
		if err != nil {
			return fmt.Errorf("initialize runtime: %w", err)
		}

		if closer, ok := runtime.(interface{ Close() }); ok {
			defer closer.Close()
		}
	}

	auth.WithLoginSource(service.PluginLogins(cfg.origin.URL, secretstore.Store{Directory: filepath.Join(cfg.stateDir, "plugin-secrets")}))

	if err := auth.ConfigureLoginProviders(ctx, cfg.oidc); err != nil {
		return err
	}

	setupToken, err := auth.PrepareSetup(ctx)
	if err != nil {
		return fmt.Errorf("prepare administrator setup: %w", err)
	}

	if setupToken != "" {
		slog.Info("Administrator setup token: " + setupToken)
	}

	var hub *agents.Hub

	remote := runtime

	var agentTLS *tls.Config

	if cfg.agentListen != "" {
		authority, err := agents.LoadAuthority(filepath.Join(cfg.stateDir, "spark-authority.json"))
		if err != nil {
			return fmt.Errorf("load agent authority: %w", err)
		}

		hub = agents.NewHub(repository.NewEnrollmentRepository(db.ORM()), authority)
		defer hub.Close()

		remote = hub
		agentTLS = hub.TLSConfig()

		var serverCA func() []byte

		if cfg.tlsCert != "" {
			certificate, err := tls.LoadX509KeyPair(cfg.tlsCert, cfg.tlsKey)
			if err != nil {
				return fmt.Errorf("load agent HTTPS certificate: %w", err)
			}

			agentTLS.Certificates = []tls.Certificate{certificate}
		} else {
			server, err := agents.LoadServerTLS(cfg.stateDir, agentCertificateHosts(cfg.endpoint))
			if err != nil {
				return fmt.Errorf("load generated agent HTTPS certificate: %w", err)
			}

			agentTLS.GetCertificate = server.GetCertificate
			serverCA = server.PEM
		}

		hub.WithEnrollmentEndpoint(cfg.endpoint, serverCA)
	}

	objectStore, err := backupstorage.New(ctx, cfg.storage)
	if err != nil {
		return fmt.Errorf("configure backup storage: %w", err)
	}

	var remoteBackups service.BackupStorage
	if objectStore != nil {
		remoteBackups = objectStore
	}

	discordClient := options.Discord
	if discordClient == nil {
		discordClient = discord.NewClient("", nil)
	}

	services := app.New(db, auth, app.Options{
		Runtime:        remote,
		StateDir:       cfg.stateDir,
		PushSubject:    cfg.origin.URL,
		MaxUploadBytes: cfg.maxUploadBytes,
		BackupStorage:  remoteBackups,
		QueueExternal:  apprise != nil,
		Discord:        discordClient,
	})
	deployment := services.Deployment
	games := services.Games
	games.Events.Retention = cfg.eventRetention
	games.Events.MaxPerServer = cfg.eventMaximum

	if hub != nil {
		hub.WithGameIntegrations(games.Receive)
		hub.WithGameMedia(games.Media.Receive)
	}

	if source, ok := runtime.(EmberUpdateFetcher); ok {
		deployment.Embers.Updates.WithFetcher(source.FetchEmberUpdate)
	}

	if source, ok := runtime.(PluginUpdateFetcher); ok {
		services.Plugins.Updates.WithFetcher(source.FetchPluginUpdate)
	}

	if source, ok := runtime.(SparkVersionFetcher); ok {
		deployment.Sparks.Updates.WithFetcher(source.LatestSparkVersion)
	}

	resources := services.History
	resources.Interval, resources.Retention = cfg.resourceInterval, cfg.resourceRetention

	activity := services.Activity
	activity.Retention = cfg.retention
	services.Integrations.WithNotificationRetention(cfg.retention.NotificationAge())
	notifications := services.Notifications
	notifications.Config, notifications.Apprise = cfg.alerts, apprise

	themeCatalog := themes.LoadDirectory(filepath.Join(cfg.stateDir, "themes"))
	handler := services.API(cfg.origin).WithThemeCatalog(themeCatalog).WithAgentHub(hub).Handler()

	handler = webui.Handler(handler)
	if options.WrapHandler != nil {
		handler = options.WrapHandler(handler)
	}

	admin := newHTTPServer(ctx, handler)

	var gateway *filesftp.Server

	if cfg.sftpListen != "" {
		key, err := filesftp.HostKey(cfg.sftpKey)
		if err != nil {
			return fmt.Errorf("load SFTP host identity: %w", err)
		}

		gateway = &filesftp.Server{Auth: auth, Lifecycle: services.Lifecycle, Audit: activity.Store, HostKey: key}
	}

	updates := service.NewUpdateScheduler(services.PanelUpdates, deployment.Embers.Updates, services.Plugins.Updates)

	updates.Start(ctx)
	defer updates.Close()

	if err := games.Events.Start(ctx); err != nil {
		return err
	}
	defer games.Events.Close()

	deployment.Sparks.Updates.Start(ctx)

	services.Jobs.Start(ctx)
	defer services.Jobs.Close()

	if publisher, ok := runtime.(GameIntegrationStarter); ok {
		defer publisher.StartGameIntegrations(ctx, games)()
	}

	if err := activity.Start(ctx); err != nil {
		return fmt.Errorf("start schedules: %w", err)
	}
	defer activity.Close()

	services.Backups.Start(ctx)
	defer services.Backups.Close()

	if err := notifications.Start(ctx); err != nil {
		return fmt.Errorf("start notifications: %w", err)
	}
	defer notifications.Close()

	services.Push.Start(ctx)
	defer services.Push.Close()

	if err := resources.Start(ctx); err != nil {
		return fmt.Errorf("start resource history: %w", err)
	}
	defer resources.Close()

	services.Statuses.Start(ctx)
	defer services.Statuses.Close()

	services.Integrations.Start(ctx)
	defer services.Integrations.Close()

	services.Plugins.Start(ctx)
	defer services.Plugins.Close()

	var active []*http.Server

	var listeners []net.Listener

	defer func() {
		for _, server := range active {
			_ = server.Close()
		}

		for _, listener := range listeners {
			_ = listener.Close()
		}
	}()

	listenConfig := net.ListenConfig{}

	listener, err := listenConfig.Listen(ctx, "tcp", cfg.listen)
	if err != nil {
		return fmt.Errorf("listen for admin API: %w", err)
	}

	listeners = append(listeners, listener)
	active = append(active, admin)

	if hub != nil {
		listener, err := listenConfig.Listen(ctx, "tcp", cfg.agentListen)
		if err != nil {
			return fmt.Errorf("listen for agents: %w", err)
		}

		listeners = append(listeners, tls.NewListener(listener, agentTLS))
		active = append(active, newHTTPServer(ctx, hub.Handler()))
	}

	stopped := make(chan error, len(active)+1)

	if gateway != nil {
		listener, err := listenConfig.Listen(ctx, "tcp", cfg.sftpListen)
		if err != nil {
			return fmt.Errorf("listen for SFTP: %w", err)
		}

		defer func() { _ = listener.Close() }()

		go func() { stopped <- gateway.Serve(ctx, listener) }()

		slog.Info("Campfire SFTP listener started", "address", listener.Addr())
	}

	for i, server := range active {
		go func() { stopped <- server.Serve(listeners[i]) }()

		slog.Info("Campfire listener started", "address", listeners[i].Addr(), "agents", i > 0)
	}

	select {
	case err := <-stopped:
		return fmt.Errorf("campfire listener stopped: %w", err)
	case <-ctx.Done():
		if hub != nil {
			hub.Close()
		}

		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()

		for _, server := range active {
			if err := server.Shutdown(shutdownCtx); err != nil {
				_ = server.Close()
				return fmt.Errorf("shutdown API: %w", err)
			}
		}

		return nil
	}
}

func newHTTPServer(ctx context.Context, handler http.Handler) *http.Server {
	return &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
}
