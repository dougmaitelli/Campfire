package api

import (
	integrationservice "campfire/internal/campfire/service/integrations"
	"campfire/internal/campfire/statuspage"
	"campfire/internal/shared/limits"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/service"
)

// Keep the negotiated language request-local without buffering streams. Unwrap
// preserves ResponseController support through the audit and language middleware.
type languageWriter struct {
	http.ResponseWriter
	requested, saved string
}

func (w *languageWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func languageResponse(w http.ResponseWriter) *languageWriter {
	for {
		if lw, ok := w.(*languageWriter); ok {
			return lw
		}

		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}

		w = u.Unwrap()
	}
}
func accountLanguage(w http.ResponseWriter, saved string) {
	if lw := languageResponse(w); lw != nil {
		lw.saved = saved
	}
}
func negotiateLanguage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&languageWriter{ResponseWriter: w, requested: r.Header.Get("Accept-Language")}, r)
	})
}

type errorText struct{ code, en, pt string }

var invalidJSON = errorText{"request.invalid_json", "invalid JSON request", "Solicitação JSON inválida."}
var credentials = errorText{"auth.credentials", "sign in with valid account credentials", "Entre com credenciais válidas."}
var csrf = errorText{"auth.csrf", "invalid CSRF token; reload and try again", "Token CSRF inválido; recarregue a página e tente novamente."}
var internalError = errorText{"internal", "internal server error", "Erro interno do servidor."}
var verificationFailed = errorText{"auth.verification_failed", "verification failed; check your credentials and use a fresh authenticator code or an unused recovery code", "Falha na verificação. Confira suas credenciais e use um novo código do autenticador ou um código de recuperação ainda não utilizado."}
var jsonRequired = errorText{"request.content_type", "Content-Type must be application/json", "O cabeçalho Content-Type deve ser application/json."}
var adminRequired = errorText{"access.admin_required", "Admin access is required.", "É necessário ter acesso de administrador."}
var previewReadOnly = errorText{"access.view_as_read_only", "View as is read-only. Return to Admin to make changes.", "O modo de visualização não permite alterações. Volte à conta de administrador para fazer mudanças."}
var localLoginDisabled = errorText{"auth.local_disabled", "local login is disabled; sign in with OIDC", "O login local está desativado. Entre com OIDC."}
var knownErrors = map[error]errorText{
	service.ErrAuthInput:                    {"auth.input", service.ErrAuthInput.Error(), credentialRequirementsPT()},
	service.ErrAdminExists:                  {"auth.admin_exists", service.ErrAdminExists.Error(), "O administrador já foi configurado."},
	statuspage.ErrInput:                     {"status.input", statuspage.ErrInput.Error(), "Informe um título, um identificador de URL exclusivo (3 a 64 letras minúsculas, dígitos ou hífens) e até 50 servidores distintos com nomes públicos."},
	statuspage.ErrNotFound:                  {"status.not_found", statuspage.ErrNotFound.Error(), "Página de status não encontrada."},
	statuspage.ErrConflict:                  {"status.conflict", statuspage.ErrConflict.Error(), "A URL da página de status já está em uso."},
	statuspage.ErrLimit:                     {"status.limit", statuspage.ErrLimit.Error(), "São permitidas no máximo 100 páginas de status."},
	repository.ErrActivityInput:             {"activity.input", repository.ErrActivityInput.Error(), "Filtro ou cursor de atividade inválido."},
	repository.ErrIntegrationConflict:       {"integration.conflict", "Integration settings changed or have server bindings. Reload before changing the bot or Discord server.", "As configurações da integração mudaram ou existem vínculos com servidores. Recarregue antes de alterar o bot ou o servidor do Discord."},
	integrationservice.ErrIntegrationInput:  {"integration.input", integrationservice.ErrIntegrationInput.Error(), "Configurações da integração inválidas."},
	integrationservice.ErrSecretUnavailable: {"integration.credentials", integrationservice.ErrSecretUnavailable.Error(), "Credenciais da integração indisponíveis. Verifique o diretório de estado do painel."},
	service.ErrSparkPrune:                   {"spark.prune", "Spark must be connected and enabled before pruning.", "Conecte e habilite o Spark antes de limpar seus recursos."},
	repository.ErrAccessDenied:              {"access.denied", repository.ErrAccessDenied.Error(), "Você não tem permissão para esta ação."},
	repository.ErrAccessInput:               {"access.invalid", repository.ErrAccessInput.Error(), "Conta, função ou atribuição de servidor inválida."},
	repository.ErrEmailRequired:             {"account.email", repository.ErrEmailRequired.Error(), "Um endereço de e-mail válido é obrigatório."},
	repository.ErrAccessConflict:            {"access.conflict", repository.ErrAccessConflict.Error(), "A conta ou função já está em uso."},
	repository.ErrAccessNotFound:            {"access.not_found", repository.ErrAccessNotFound.Error(), "Conta ou função não encontrada."},
	repository.ErrLastAdmin:                 {"account.last_admin", repository.ErrLastAdmin.Error(), "É necessário pelo menos um administrador habilitado."},
	service.ErrAuthRate:                     {"auth.rate", service.ErrAuthRate.Error(), "Muitas tentativas. Tente novamente em um minuto."},
	service.ErrMFACode:                      {"auth.code", service.ErrMFACode.Error(), "Código inválido ou já usado. Use um novo código do autenticador ou um código de recuperação ainda não utilizado."},
	repository.ErrMFARequired:               {"auth.mfa_required", repository.ErrMFARequired.Error(), "Insira um código do autenticador ou um código de recuperação."},
	service.ErrSparkNotFound:                {"spark.not_found", service.ErrSparkNotFound.Error(), "Spark não encontrado."},
	service.ErrServerNotFound:               {"server.not_found", service.ErrServerNotFound.Error(), "Servidor não encontrado."},
	service.ErrEmberNotFound:                {"ember.not_found", service.ErrEmberNotFound.Error(), "Ember não encontrado."},
	repository.ErrNotificationNotFound:      {"notification.not_found", repository.ErrNotificationNotFound.Error(), "Notificação não encontrada."},
	repository.ErrIntegrationNotFound:       {"integration.not_found", repository.ErrIntegrationNotFound.Error(), "Integração não encontrada."},
	repository.ErrIntegrationDisabled:       {"integration.disabled", repository.ErrIntegrationDisabled.Error(), "A conexão ou associação da integração está desativada."},
	repository.ErrLogAlertNotFound:          {"log_alert.not_found", repository.ErrLogAlertNotFound.Error(), "Alerta de log não encontrado."},
	repository.ErrJobActive:                 {"job.active", repository.ErrJobActive.Error(), "Conclua ou cancele a tarefa ativa do servidor primeiro."},
	repository.ErrJobState:                  {"job.state", repository.ErrJobState.Error(), "A tarefa mudou ou não permite esta operação."},
	repository.ErrServerDeleting:            {"server.deleting", repository.ErrServerDeleting.Error(), "Há uma exclusão de servidor pendente. Tente excluí-lo novamente antes de realizar outras operações."},
	repository.ErrSparkInUse:                {"spark.in_use", repository.ErrSparkInUse.Error(), "Mova ou exclua os servidores deste Spark e conclua as transferências antes de removê-lo."},
	repository.ErrSparkArchives:             {"spark.archives", repository.ErrSparkArchives.Error(), "Este Spark ainda contém backups independentes. Exporte ou copie os arquivos necessários e depois exclua-os antes de remover o Spark."},
	repository.ErrEmberInUse:                {"ember.in_use", repository.ErrEmberInUse.Error(), "Reatribua ou exclua os servidores deste Ember antes de excluí-lo."},
	service.ErrServerActive:                 {"server.active", service.ErrServerActive.Error(), "Pare o servidor antes de alterar a configuração."},
	service.ErrDeploymentUnavailable:        {"server.delivery_unavailable", service.ErrDeploymentUnavailable.Error(), "O envio da configuração do servidor está indisponível."},
	service.ErrInvalidServer:                {"server.invalid", service.ErrInvalidServer.Error(), "Configuração de servidor inválida."},
	service.ErrInvalidEmber:                 {"ember.invalid", service.ErrInvalidEmber.Error(), "Definição de Ember inválida."},
	service.ErrInvalidSpark:                 {"spark.invalid_name", service.ErrInvalidSpark.Error(), "O nome deve conter de 1 a 100 caracteres, sem caracteres de controle."},
	service.ErrInvalidDescription:           {"spark.invalid_description", service.ErrInvalidDescription.Error(), "A descrição pode ter até 1000 caracteres, sem caracteres de controle além de quebras de linha e tabulações."},
	service.ErrEmptySparkUpdate:             {"spark.empty_update", service.ErrEmptySparkUpdate.Error(), "Informe ao menos um campo editável do Spark."},
	service.ErrInvalidSettings:              {"spark.invalid_settings", service.ErrInvalidSettings.Error(), "Configurações de capacidade ou rede do Spark inválidas."},
	service.ErrSparkConflict:                {"spark.conflict", service.ErrSparkConflict.Error(), "Já existe um Spark com esse nome."},
	service.ErrSparkReservations:            {"spark.reservations", service.ErrSparkReservations.Error(), "As alterações no Spark invalidariam reservas de servidores existentes."},
	service.ErrSparkReinstall:               {"spark.reinstall", service.ErrSparkReinstall.Error(), "O Spark deve estar conectado, permitir reinstalação remota e usar a versão incluída no painel."},
	service.ErrSparkUpdate:                  {"spark.update", service.ErrSparkUpdate.Error(), "O Spark deve estar conectado, permitir atualizações remotas e precisar da versão selecionada do painel."},
	repository.ErrServerPlacement:           {"server.placement", repository.ErrServerPlacement.Error(), "O Spark não existe, está desativado ou não oferece as portas solicitadas."},
	repository.ErrServerNameConflict:        {"server.name_conflict", repository.ErrServerNameConflict.Error(), "Já existe um servidor com esse nome."},
	repository.ErrServerConflict:            {"server.conflict", repository.ErrServerConflict.Error(), "Conflito no nome do servidor ou na reserva de recursos ou portas."},
	repository.ErrResourceHistoryPending:    {"history.pending", repository.ErrResourceHistoryPending.Error(), "A compactação do histórico ainda está em andamento. Tente novamente em breve."},
	service.ErrResourceHistoryInput:         {"history.invalid", service.ErrResourceHistoryInput.Error(), "Intervalo ou limite de pontos inválido para o histórico de recursos."},
}

// catalogError walks from the most specific cause to its category. A batch of
// reservation conflicts has one general code and keeps its full list of details.
func catalogError(err error) (errorText, bool) {
	for err != nil {
		// Look up this exact node before following its cause (a duplicate name
		// also satisfies errors.Is(..., ErrServerConflict)).
		if reflect.ValueOf(err).Comparable() {
			if text, ok := knownErrors[err]; ok {
				return text, true
			}
		}

		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			causes := joined.Unwrap()
			if len(causes) == 1 {
				err = causes[0]
				continue
			}

			if errors.Is(err, repository.ErrServerConflict) {
				return knownErrors[repository.ErrServerConflict], true
			}

			for _, cause := range causes {
				if m, ok := catalogError(cause); ok {
					return m, true
				}
			}

			break
		}

		err = errors.Unwrap(err)
	}

	return errorText{}, false
}

func credentialRequirementsPT() string {
	rules := []string{fmt.Sprintf("pelo menos %d caracteres", limits.PasswordMin)}
	if limits.PasswordRequireUppercase {
		rules = append(rules, "uma letra maiúscula")
	}

	if limits.PasswordRequireLowercase {
		rules = append(rules, "uma letra minúscula")
	}

	if limits.PasswordRequireNumber {
		rules = append(rules, "um número")
	}

	if limits.PasswordRequireSymbol {
		rules = append(rules, "um símbolo")
	}

	return fmt.Sprintf("Use um nome de usuário de %d a %d letras, números, pontos, hífens ou sublinhados. Requisitos da senha: %s.", limits.UsernameMin, limits.UsernameMax, strings.Join(rules, ", "))
}

// Translate only authored error templates; never interpret an arbitrary agent or
// user string as a translation key. Joined reservation errors keep each reason.
func portugueseDetail(err error) string {
	if detail := locale.PortugueseValidation(err); detail != "" {
		return detail
	}

	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var parts []string

		for _, cause := range joined.Unwrap() {
			part := portugueseDetail(cause)
			if part == "" {
				return ""
			}

			parts = append(parts, part)
		}

		return strings.Join(parts, "\n")
	}

	if m, ok := catalogError(err); ok && m.en == err.Error() {
		return m.pt
	}

	return ""
}

func writeValidation(w http.ResponseWriter, code string, err error) {
	writeMessage(w, http.StatusBadRequest, errorText{code, err.Error(), portugueseDetail(err)}, nil)
}

func responseLanguage(w http.ResponseWriter) string {
	if lw := languageResponse(w); lw != nil {
		return locale.Resolve(lw.requested, lw.saved)
	}

	return "en"
}

func writeMessage(w http.ResponseWriter, status int, m errorText, fields map[string]any) {
	lang := responseLanguage(w)

	text := m.en
	if lang == "pt" && m.pt != "" {
		text = m.pt
	} else {
		lang = "en"
	}

	w.Header().Set("Content-Language", lang)
	w.Header().Add("Vary", "Accept-Language")

	if fields == nil {
		fields = map[string]any{}
	}

	fields["error"], fields["code"] = text, m.code
	writeJSON(w, status, fields)
}
