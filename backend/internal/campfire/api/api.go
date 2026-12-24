// Package api provides HTTP transport and thin request handlers.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
	integrationservice "campfire/internal/campfire/service/integrations"
	"campfire/internal/campfire/service/integrations/discord"
	"campfire/internal/campfire/statuspage"
	"campfire/internal/campfire/themes"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// API translates HTTP requests into service calls.
type API struct {
	themeCatalog    themes.Catalog
	panelVersion    func() string
	sparks          *service.SparkService
	embers          *service.EmberService
	servers         *service.ServerService
	agents          *agents.Hub
	lifecycle       *service.ServerLifecycleService
	backups         *service.BackupService
	eventStore      *repository.GameEventRepository
	mediaStore      *repository.GameMediaRepository
	gameLabels      func(context.Context, string) (model.GameFieldLabels, error)
	alertStore      *repository.LogAlertRepository
	jobs            *repository.JobRepository
	copyService     *service.CopyService
	transferService *service.TransferService
	auth            *service.AuthService
	access          *service.AccessService
	origin          panelorigin.Origin
	oidc            *service.OIDCService
	activity        *service.ActivityService
	serverActivity  *repository.ServerActivityRepository
	notifications   *service.NotificationService
	push            *service.PushService
	integrations    *integrationservice.DiscordIntegrationService
	plugins         *service.PluginService
	pluginUploads   chan struct{}
	pageLoads       chan struct{}
	backupImports   *service.BackupRecoveryService
	statusPages     *service.StatusPageService
	now             func() time.Time
}

// WithThemeCatalog publishes the startup theme catalog, including to signed-out browsers.
func (a *API) WithThemeCatalog(c themes.Catalog) *API { a.themeCatalog = c; return a }

// WithClock sets the time source for API timestamps and calendar previews.
func (a *API) WithClock(now func() time.Time) *API {
	a.now = now
	return a
}

// WithNotifications enables personal inboxes and monitoring notification controls.
func (a *API) WithNotifications(notifications *service.NotificationService) *API {
	a.notifications = notifications
	return a
}

// WithPush enables browser-session-bound subscriptions for installed apps.
func (a *API) WithPush(push *service.PushService) *API {
	a.push = push
	return a
}

// WithIntegrations enables administrator-only external integration setup.
func (a *API) WithIntegrations(integration *integrationservice.DiscordIntegrationService) *API {
	a.integrations = integration
	return a
}

// WithActivity enables schedules, retained executions and the audit boundary.
func (a *API) WithActivity(activity *service.ActivityService) *API { a.activity = activity; return a }

// WithServerActivity enables the unified read model over retained server history.
func (a *API) WithServerActivity(store *repository.ServerActivityRepository) *API {
	a.serverActivity = store
	return a
}

// WithOIDC enables the optional provider login routes.
func (a *API) WithOIDC(provider *service.OIDCService) *API { a.oidc = provider; return a }

// WithAuthentication enables the mandatory administrator boundary for all panel routes.
func (a *API) WithAuthentication(auth *service.AuthService, origin panelorigin.Origin) *API {
	a.auth = auth
	if auth != nil {
		a.access = auth.Access()
	}

	a.origin = origin

	return a
}

// WithBackups enables the managed backup catalog and retention policies.
func (a *API) WithBackups(backups *service.BackupService) *API {
	a.backups = backups
	return a
}

// WithWorkflows registers copy and transfer services. Transfers also require WithJobs.
func (a *API) WithWorkflows(copies *service.CopyService, transfers *service.TransferService) *API {
	a.copyService, a.transferService = copies, transfers
	return a
}

// WithJobs enables retained job history, retries and cancellation.
func (a *API) WithJobs(store *repository.JobRepository) *API {
	a.jobs = store
	return a
}

// WithGameData supplies stored game events, media, and state field labels.
func (a *API) WithGameData(events *repository.GameEventRepository, media *repository.GameMediaRepository, labels func(context.Context, string) (model.GameFieldLabels, error)) *API {
	a.eventStore, a.mediaStore, a.gameLabels = events, media, labels
	return a
}

// WithLogAlerts enables listing and dismissing detected log alerts.
func (a *API) WithLogAlerts(store *repository.LogAlertRepository) *API {
	a.alertStore = store
	return a
}

// WithLifecycle enables server operations and configuration delivery.
func (a *API) WithLifecycle(lifecycle *service.ServerLifecycleService) *API {
	a.lifecycle = lifecycle
	return a
}

// WithAgentHub enables remote node enrollment and connection status.
func (a *API) WithAgentHub(hub *agents.Hub) *API { a.agents = hub; return a }

// WithBackupImports enables archive staging, preview and recovery.
func (a *API) WithBackupImports(imports *service.BackupRecoveryService) *API {
	a.backupImports = imports
	return a
}

// New constructs the HTTP API with its application service.
func New(sparks *service.SparkService, embers *service.EmberService, servers *service.ServerService) *API {
	return &API{sparks: sparks, embers: embers, servers: servers, now: time.Now}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write API response", "error", err)
	}
}

func writeError(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "internal server error"

	var commandError *protocol.CommandError

	switch {
	// Plugin failures may wrap untrusted package content or configuration.
	// Only expose the localized category, never the underlying detail.
	case errors.Is(err, plugins.ErrInvalid):
		status, err = http.StatusBadRequest, plugins.ErrInvalid
	case errors.Is(err, plugins.ErrScope):
		status, err = http.StatusBadRequest, plugins.ErrScope
	case errors.Is(err, plugins.ErrQueueFull):
		status, err = http.StatusConflict, plugins.ErrQueueFull
	case errors.Is(err, plugins.ErrManualLimit):
		status, err = http.StatusTooManyRequests, plugins.ErrManualLimit
	case errors.Is(err, plugins.ErrConflict):
		status, err = http.StatusConflict, plugins.ErrConflict
	case errors.Is(err, plugins.ErrNotFound):
		status, err = http.StatusNotFound, plugins.ErrNotFound
	case errors.Is(err, plugins.ErrModuleUnavailable):
		status, err = http.StatusServiceUnavailable, plugins.ErrModuleUnavailable
	case errors.Is(err, plugins.ErrUnavailable):
		status, err = http.StatusServiceUnavailable, plugins.ErrUnavailable
	case errors.Is(err, plugins.ErrUpdateBusy):
		status, err = http.StatusServiceUnavailable, plugins.ErrUpdateBusy
	case errors.Is(err, plugins.ErrUpdateTimeout):
		status, err = http.StatusGatewayTimeout, plugins.ErrUpdateTimeout
	case errors.Is(err, statuspage.ErrInput):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, statuspage.ErrNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, statuspage.ErrConflict), errors.Is(err, statuspage.ErrLimit):
		status, message = http.StatusConflict, err.Error()
	case discord.IsError(err):
		writeMessage(w, http.StatusBadRequest, errorText{code: "discord.request", detail: err, fallback: err.Error()}, nil)
		return
	case errors.Is(err, integrationservice.ErrIntegrationInput):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, repository.ErrIntegrationConflict):
		status, err = http.StatusConflict, repository.ErrIntegrationConflict
	case errors.Is(err, repository.ErrIntegrationDisabled):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, integrationservice.ErrCredentialsUnavailable):
		status, message = http.StatusServiceUnavailable, err.Error()
	case errors.Is(err, service.ErrSparkReinstall):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, repository.ErrResourceHistoryPending):
		status, message = http.StatusServiceUnavailable, err.Error()
	case errors.Is(err, service.ErrResourceHistoryInput):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, service.ErrSparkPrune):
		status, err = http.StatusConflict, service.ErrSparkPrune
	case errors.As(err, &commandError) && commandError.Code == protocol.ErrorPruneFailed:
		status, message = http.StatusConflict, commandError.Message
	case errors.Is(err, service.ErrSparkUpdate):
		status, message = http.StatusConflict, err.Error()
	case errors.As(err, &commandError) && commandError.Code == protocol.ErrorUpdateFailed:
		status, message = http.StatusConflict, commandError.Message
	case errors.As(err, &commandError) && commandError.Code == protocol.ErrorUnsupportedCapability:
		status, message = http.StatusConflict, commandError.Message
	case errors.Is(err, repository.ErrAccessDenied):
		status, message = http.StatusForbidden, err.Error()
	case errors.Is(err, repository.ErrJobActive), errors.Is(err, repository.ErrJobState), errors.Is(err, repository.ErrServerDeleting):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, repository.ErrSparkInUse), errors.Is(err, repository.ErrSparkArchives), errors.Is(err, repository.ErrEmberInUse):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, repository.ErrAccessInput), errors.Is(err, service.ErrAuthInput):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, repository.ErrScheduleChanged):
		status, message = http.StatusPreconditionFailed, err.Error()
	case errors.Is(err, repository.ErrAccessConflict), errors.Is(err, repository.ErrLastAdmin):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, repository.ErrAccessNotFound), errors.Is(err, repository.ErrIntegrationNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, repository.ErrNotificationNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, repository.ErrLogAlertNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, service.ErrServerActive):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, service.ErrDeploymentUnavailable):
		status, err = http.StatusServiceUnavailable, service.ErrDeploymentUnavailable
	case errors.Is(err, service.ErrInvalidSpark), errors.Is(err, service.ErrInvalidDescription), errors.Is(err, service.ErrEmptySparkUpdate), errors.Is(err, service.ErrInvalidSettings), errors.Is(err, service.ErrInvalidEmber), errors.Is(err, service.ErrInvalidServer):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, repository.ErrServerPlacement), errors.Is(err, repository.ErrServerConflict):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, service.ErrSparkConflict):
		status, err = http.StatusConflict, service.ErrSparkConflict
	case errors.Is(err, service.ErrSparkNotFound):
		status, err = http.StatusNotFound, service.ErrSparkNotFound
	case errors.Is(err, service.ErrEmberNotFound), errors.Is(err, service.ErrServerNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, service.ErrServerConflict), errors.Is(err, service.ErrSparkReservations):
		status, message = http.StatusConflict, err.Error()
	default:
		slog.Error("API request failed", "error", err)
	}

	if status == http.StatusInternalServerError {
		writeMessage(w, status, internalError, nil)
		return
	}

	if m, ok := catalogError(err); ok {
		if _, exact := exactCatalogError(err); !exact {
			m.detail, m.fallback = err, message
		}

		writeMessage(w, status, m, nil)

		return
	}

	writeJSON(w, status, map[string]string{"error": message})
}
