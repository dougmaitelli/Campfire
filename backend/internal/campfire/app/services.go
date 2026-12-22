// Package app constructs the panel's services without starting their workers or listeners.
package app

import (
	"path/filepath"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/secretstore"
	"campfire/internal/campfire/service"
	"campfire/internal/campfire/service/integrations"
	"campfire/internal/campfire/service/integrations/discord"
	"campfire/internal/shared/model"
)

// Runtime connects the panel to its assigned Sparks.
type Runtime interface {
	service.SparkConnectivity
	service.ConfigurationDispatcher
}

// Options supplies process-specific dependencies and storage settings.
type Options struct {
	Runtime        Runtime
	StateDir       string
	PushSubject    string // Operator's HTTPS panel origin, used to identify Web Push requests.
	MaxUploadBytes int64
	BackupStorage  service.BackupStorage
	QueueExternal  bool
	Discord        *discord.Client
}

// Services is the configured panel. The caller owns worker startup and shutdown.
type Services struct {
	Deployment    *service.DeploymentService
	Jobs          *service.JobService
	Notifications *service.NotificationService
	Push          *service.PushService
	Statuses      *service.RuntimeStatusService
	Games         *service.GameIntegrationService
	Integrations  *integrations.DiscordIntegrationService
	Plugins       *service.PluginService
	PanelUpdates  *service.PanelUpdateService

	auth           *service.AuthService
	imports        *service.BackupRecoveryService
	pages          *service.StatusPageService
	logAlerts      *repository.LogAlertRepository
	serverActivity *repository.ServerActivityRepository
}

// New connects the services used by both the panel executable and the browser harness.
func New(db *database.Database, auth *service.AuthService, opts Options) *Services {
	orm := db.ORM()
	publisher := repository.NewEventPublisher(orm, opts.QueueExternal)
	embers := service.NewEmberService(repository.NewEmberRepository(orm))
	embers.Updates = service.NewEmberUpdateService(embers, repository.NewEmberUpdateRepository(orm))
	sparks := service.NewSparkService(repository.NewSparkRepository(orm), opts.Runtime)
	updater, _ := opts.Runtime.(service.SparkUpdater)
	sparks.Updates = service.NewSparkUpdateService(sparks, updater)
	servers := service.NewServerService(repository.NewServerRepository(orm), embers).WithSparks(sparks)
	deployment := &service.DeploymentService{Servers: servers, Sparks: sparks, Embers: embers, Remote: opts.Runtime, MaxUploadBytes: opts.MaxUploadBytes}
	servers.WithRuntimeGuard(deployment)

	games := &service.GameIntegrationService{
		Servers: servers,
		Events:  service.NewGameEventService(repository.NewGameEventRepository(orm, publisher)),
		Media:   service.NewGameMediaService(repository.NewGameMediaRepository(orm, publisher)),
	}
	deployment.WithGameState(games)
	deployment.Transfers = service.NewTransferService(repository.NewTransferRepository(orm, publisher), deployment)
	deployment.Copies = service.NewCopyService(repository.NewCopyRepository(orm, publisher), deployment)

	handlers := map[model.JobType]service.JobHandler{
		model.JobCopy:     deployment.Copies.JobHandler(),
		model.JobTransfer: deployment.Transfers.JobHandler(),
	}

	if wrapper, ok := opts.Runtime.(interface {
		WrapJobHandler(service.JobHandler) service.JobHandler
	}); ok {
		for kind, handler := range handlers {
			handlers[kind] = wrapper.WrapJobHandler(handler)
		}
	}

	jobs := service.NewJobService(repository.NewJobRepository(orm, publisher), handlers)
	deployment.Activity = service.NewActivityService(repository.NewActivityRepository(orm, publisher), deployment, auth)
	deployment.History = service.NewResourceHistoryService(repository.NewResourceHistoryRepository(orm, publisher), deployment)
	notifications := service.NewNotificationService(repository.NewNotificationRepository(orm), deployment, auth)
	deployment.History.Notifications = notifications
	logAlerts := repository.NewLogAlertRepository(orm)
	deployment.ObserveLogAlerts = (&service.LogAlertService{Store: logAlerts, Notifications: notifications}).Observe
	deployment.Crashes = repository.NewCrashRepository(orm)

	imports := service.NewBackupImports(opts.StateDir, service.BackupStagingCopies*deployment.UploadLimit())
	deployment.Backups = service.NewBackupService(repository.NewBackupRepository(orm), deployment, opts.BackupStorage)
	deployment.Backups.LibraryDirectory = imports.ArchiveDirectory()

	integration := integrations.NewDiscordIntegrationService(orm, secretstore.Store{Directory: filepath.Join(opts.StateDir, "integration-secrets")}, opts.Discord).WithCards(deployment)
	pages := &service.StatusPageService{Store: repository.NewStatusPageRepository(orm), Deployment: deployment, Discord: integration}
	integration.WithStatusPageCards(pages.StatusPageCard)

	return &Services{
		Deployment:     deployment,
		Jobs:           jobs,
		Notifications:  notifications,
		Push:           service.NewPushService(repository.NewPushRepository(orm), opts.StateDir, opts.PushSubject),
		Statuses:       service.NewRuntimeStatusService(deployment),
		Games:          games,
		Integrations:   integration,
		Plugins:        service.NewPluginService(orm, opts.StateDir, deployment),
		PanelUpdates:   service.NewPanelUpdateService(),
		auth:           auth,
		imports:        &service.BackupRecoveryService{Sessions: imports, Backups: deployment.Backups, Embers: embers, Servers: servers, Access: auth.Access()},
		pages:          pages,
		logAlerts:      logAlerts,
		serverActivity: repository.NewServerActivityRepository(orm),
	}
}

// API exposes the configured services over HTTP, independently of their worker lifecycle.
func (s *Services) API(origin panelorigin.Origin) *api.API {
	d := s.Deployment

	return api.New(d.Sparks, d.Embers, d.Servers).
		WithDeployment(d).
		WithGameData(s.Games.Events.Store, s.Games.Media.Store, s.Games.StateLabels).
		WithLogAlerts(s.logAlerts).
		WithJobs(s.Jobs.Store).
		WithBackupImports(s.imports).
		WithActivity(d.Activity).
		WithNotifications(s.Notifications).
		WithPush(s.Push).
		WithIntegrations(s.Integrations).
		WithPlugins(s.Plugins).
		WithPanelUpdates(s.PanelUpdates.AvailableVersion).
		WithStatusPages(s.pages).
		WithServerActivity(s.serverActivity).
		WithAuthentication(s.auth, origin)
}
