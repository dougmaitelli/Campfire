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
	Lifecycle     *service.ServerLifecycleService
	Backups       *service.BackupService
	Activity      *service.ActivityService
	History       *service.ResourceHistoryService
	Observer      *service.RuntimeObserver
	Locks         *service.ServerLockManager
	Jobs          *service.JobService
	Copies        *service.CopyService
	Transfers     *service.TransferService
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
	lifecycle := service.NewServerLifecycleService(servers, sparks, embers, opts.Runtime)
	lifecycle.MaxUploadBytes = opts.MaxUploadBytes
	observer := &lifecycle.RuntimeObserver
	servers.WithRuntimeGuard(lifecycle)

	games := &service.GameIntegrationService{
		Servers: servers,
		Events:  service.NewGameEventService(repository.NewGameEventRepository(orm, publisher)),
		Media:   service.NewGameMediaService(repository.NewGameMediaRepository(orm, publisher)),
	}
	observer.WithGameState(games)

	jobDispatch, _ := opts.Runtime.(service.JobDispatcher)
	transfers := service.NewTransferService(repository.NewTransferRepository(orm, publisher), lifecycle, jobDispatch)
	copies := service.NewCopyService(repository.NewCopyRepository(orm, publisher), lifecycle, jobDispatch)

	handlers := map[model.JobType]service.JobHandler{
		model.JobCopy:     copies.JobHandler(),
		model.JobTransfer: transfers.JobHandler(),
	}

	if wrapper, ok := opts.Runtime.(interface {
		WrapJobHandler(service.JobHandler) service.JobHandler
	}); ok {
		for kind, handler := range handlers {
			handlers[kind] = wrapper.WrapJobHandler(handler)
		}
	}

	jobs := service.NewJobService(repository.NewJobRepository(orm, publisher), handlers)
	activity := service.NewActivityService(repository.NewActivityRepository(orm, publisher), lifecycle, auth)
	lifecycle.Activity = activity
	history := service.NewResourceHistoryService(repository.NewResourceHistoryRepository(orm, publisher), lifecycle)
	notifications := service.NewNotificationService(repository.NewNotificationRepository(orm), lifecycle, auth)
	observer.History = history
	history.Notifications = notifications
	logAlerts := repository.NewLogAlertRepository(orm)
	observer.ObserveLogAlerts = (&service.LogAlertService{Store: logAlerts, Notifications: notifications}).Observe
	observer.Crashes = repository.NewCrashRepository(orm)

	imports := service.NewBackupImports(opts.StateDir, service.BackupStagingCopies*lifecycle.UploadLimit())
	backups := service.NewBackupService(repository.NewBackupRepository(orm), lifecycle, opts.BackupStorage)
	lifecycle.Backups = backups
	copies.Backups = backups
	observer.ActiveCopies = copies.Store
	backups.ActiveCopies = copies.Store
	backups.LibraryDirectory = imports.ArchiveDirectory()

	integration := integrations.NewDiscordIntegrationService(orm, secretstore.Store{Directory: filepath.Join(opts.StateDir, "integration-secrets")}, opts.Discord).WithCards(lifecycle)
	pages := &service.StatusPageService{Store: repository.NewStatusPageRepository(orm), Lifecycle: lifecycle, Discord: integration}
	integration.WithStatusPageCards(pages.StatusPageCard)

	return &Services{
		Deployment:     &lifecycle.DeploymentService,
		Lifecycle:      lifecycle,
		Activity:       activity,
		History:        history,
		Backups:        backups,
		Observer:       observer,
		Locks:          &lifecycle.ServerLockManager,
		Jobs:           jobs,
		Copies:         copies,
		Transfers:      transfers,
		Notifications:  notifications,
		Push:           service.NewPushService(repository.NewPushRepository(orm), opts.StateDir, opts.PushSubject),
		Statuses:       service.NewRuntimeStatusService(lifecycle),
		Games:          games,
		Integrations:   integration,
		Plugins:        service.NewPluginService(orm, opts.StateDir, lifecycle),
		PanelUpdates:   service.NewPanelUpdateService(),
		auth:           auth,
		imports:        &service.BackupRecoveryService{Sessions: imports, Backups: backups, Embers: embers, Servers: servers, Access: auth.Access()},
		pages:          pages,
		logAlerts:      logAlerts,
		serverActivity: repository.NewServerActivityRepository(orm),
	}
}

// API exposes the configured services over HTTP, independently of their worker lifecycle.
func (s *Services) API(origin panelorigin.Origin) *api.API {
	d := s.Lifecycle

	return api.New(d.Sparks, d.Embers, d.Servers).
		WithLifecycle(d).
		WithGameData(s.Games.Events.Store, s.Games.Media.Store, s.Games.StateLabels).
		WithLogAlerts(s.logAlerts).
		WithJobs(s.Jobs.Store).
		WithWorkflows(s.Copies, s.Transfers).
		WithBackups(s.Backups).
		WithBackupImports(s.imports).
		WithActivity(s.Activity).
		WithNotifications(s.Notifications).
		WithPush(s.Push).
		WithIntegrations(s.Integrations).
		WithPlugins(s.Plugins).
		WithPanelUpdates(s.PanelUpdates.AvailableVersion).
		WithStatusPages(s.pages).
		WithServerActivity(s.serverActivity).
		WithAuthentication(s.auth, origin)
}
