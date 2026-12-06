package api

// Fixed errors that originate at HTTP request boundaries. Codes and status are
// independent of presentation; external responses and log text never enter here.
var (
	auditUnavailable         = localizedError("audit.unavailable")
	cardUnavailable          = localizedError("card.unavailable")
	integrationsUnavailable  = localizedError("integrations.unavailable")
	statusRate               = localizedError("status.rate")
	eventsUnavailable        = localizedError("events.unavailable")
	duplicateEventFilter     = localizedError("events.duplicate_filter")
	invalidEventRange        = localizedError("events.range")
	invalidEventFilter       = localizedError("events.filter")
	invalidJobFilter         = localizedError("job.filter")
	transfersUnavailable     = localizedError("transfer.unavailable")
	oidcDisabled             = localizedError("oidc.disabled")
	invalidActivityRange     = localizedError("activity.range")
	duplicateActivityFilter  = localizedError("activity.duplicate_filter")
	invalidActivityCursor    = localizedError("activity.cursor")
	invalidActivityType      = localizedError("activity.type")
	notificationsUnavailable = localizedError("notifications.unavailable")
	invalidWatermark         = localizedError("notifications.watermark")
	adminNotConfigured       = localizedError("auth.not_configured")
	crossOrigin              = localizedError("auth.cross_origin")
	sparkChecksUnavailable   = localizedError("spark.check_unavailable")
	sparkUpdatesUnavailable  = localizedError("spark.update_unavailable")
	agentNotConfigured       = localizedError("spark.listener")
	enrollDisabled           = localizedError("spark.enroll_disabled")
)
