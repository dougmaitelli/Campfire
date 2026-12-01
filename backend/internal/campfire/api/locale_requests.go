package api

// Fixed errors that originate at HTTP request boundaries. Codes and status are
// independent of presentation; external responses and log text never enter here.
var (
	auditUnavailable         = errorText{"audit.unavailable", "audit storage unavailable; action was not performed", "O armazenamento de auditoria está indisponível; a ação não foi executada."}
	cardUnavailable          = errorText{"card.unavailable", "server-card preview unavailable", "A prévia do cartão do servidor está indisponível."}
	integrationsUnavailable  = errorText{"integrations.unavailable", "integrations unavailable", "As integrações estão indisponíveis."}
	statusRate               = errorText{"status.rate", "Too many status requests. Try again shortly.", "Muitas solicitações de status. Tente novamente em breve."}
	eventsUnavailable        = errorText{"events.unavailable", "game events unavailable", "Os eventos do jogo estão indisponíveis."}
	duplicateEventFilter     = errorText{"events.duplicate_filter", "use each game event field filter once", "Use cada filtro de campo de evento do jogo apenas uma vez."}
	invalidEventRange        = errorText{"events.range", "invalid game event cursor or time range", "Cursor ou intervalo de tempo dos eventos do jogo inválido."}
	invalidEventFilter       = errorText{"events.filter", "invalid game event filter", "Filtro de eventos do jogo inválido."}
	invalidJobFilter         = errorText{"job.filter", "Invalid job filter", "Filtro de tarefas inválido."}
	transfersUnavailable     = errorText{"transfer.unavailable", "Spark transfers unavailable", "As transferências entre Sparks estão indisponíveis."}
	oidcDisabled             = errorText{"oidc.disabled", "OIDC is not enabled", "O OIDC não está habilitado."}
	invalidActivityRange     = errorText{"activity.range", "Invalid activity time range.", "Intervalo de tempo da atividade inválido."}
	duplicateActivityFilter  = errorText{"activity.duplicate_filter", "Use each field filter once.", "Use cada filtro de campo apenas uma vez."}
	invalidActivityCursor    = errorText{"activity.cursor", "Invalid activity cursor.", "Cursor de atividade inválido."}
	invalidActivityType      = errorText{"activity.type", "Invalid activity type.", "Tipo de atividade inválido."}
	notificationsUnavailable = errorText{"notifications.unavailable", "notifications unavailable", "As notificações estão indisponíveis."}
	invalidWatermark         = errorText{"notifications.watermark", "invalid notification watermark", "Marcador de leitura das notificações inválido."}
	adminNotConfigured       = errorText{"auth.not_configured", "administrator authentication is not configured", "A autenticação do administrador não está configurada."}
	crossOrigin              = errorText{"auth.cross_origin", "cross-origin requests are not allowed", "Solicitações de outra origem não são permitidas."}
	sparkChecksUnavailable   = errorText{"spark.check_unavailable", "Spark update checks are unavailable", "A verificação de atualizações do Spark está indisponível."}
	sparkUpdatesUnavailable  = errorText{"spark.update_unavailable", "Spark updates are unavailable", "As atualizações do Spark estão indisponíveis."}
	agentNotConfigured       = errorText{"spark.listener", "the panel agent HTTPS listener is not configured", "O serviço HTTPS do painel para agentes não está configurado."}
	enrollDisabled           = errorText{"spark.enroll_disabled", "enrollment requires an enabled Spark", "Habilite o Spark antes de cadastrá-lo."}
)
