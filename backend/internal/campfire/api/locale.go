package api

import (
	integrationservice "campfire/internal/campfire/service/integrations"
	"campfire/internal/campfire/statuspage"
	"campfire/internal/shared/limits"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
)

// Keep the negotiated language request-local without buffering streams. Unwrap
// preserves ResponseController support through the audit and language middleware.
type languageWriter struct {
	http.ResponseWriter
	requested string
	negotiate func(string, string) locale.Translator
	selected  locale.Translator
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
		lw.selected = lw.negotiate(lw.requested, saved)
	}
}
func negotiateLanguage(next http.Handler) http.Handler {
	return withLanguages(next, locale.Negotiate)
}

func withLanguages(next http.Handler, negotiate func(string, string) locale.Translator) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Accept-Language")
		next.ServeHTTP(&languageWriter{ResponseWriter: w, requested: header, negotiate: negotiate, selected: negotiate(header, "")}, r)
	})
}

type errorText struct {
	code     string
	detail   error
	fallback string
}

func localizedError(code string) errorText { return errorText{code: code} }

func (m errorText) render(t locale.Translator) string {
	if m.detail != nil {
		if t.Language() == locale.English {
			return m.fallback
		}

		return localizedDetail(t, m.detail)
	}

	if m.code == "auth.input" {
		return credentialRequirements(t)
	}

	return t.Text(m.code)
}

var invalidJSON = localizedError("request.invalid_json")
var credentials = localizedError("auth.credentials")
var csrf = localizedError("auth.csrf")
var internalError = localizedError("internal")
var verificationFailed = localizedError("auth.verification_failed")
var jsonRequired = localizedError("request.content_type")
var adminRequired = localizedError("access.admin_required")
var previewReadOnly = localizedError("access.view_as_read_only")
var localLoginDisabled = localizedError("auth.local_disabled")
var knownErrors = map[error]errorText{
	service.ErrAuthInput:                         localizedError("auth.input"),
	service.ErrAdminExists:                       localizedError("auth.admin_exists"),
	plugins.ErrInvalid:                           localizedError("plugin.invalid"),
	plugins.ErrScope:                             localizedError("plugin.scope_unavailable"),
	plugins.ErrConflict:                          localizedError("plugin.conflict"),
	plugins.ErrQueueFull:                         localizedError("plugin.queue_full"),
	plugins.ErrManualLimit:                       localizedError("plugin.manual_limit"),
	plugins.ErrNotFound:                          localizedError("plugin.not_found"),
	plugins.ErrUnavailable:                       localizedError("plugin.unavailable"),
	plugins.ErrUpdateBusy:                        localizedError("plugin.update_busy"),
	plugins.ErrUpdateTimeout:                     localizedError("plugin.update_timeout"),
	plugins.ErrModuleUnavailable:                 localizedError("plugin.module_unavailable"),
	statuspage.ErrInput:                          localizedError("status.input"),
	statuspage.ErrNotFound:                       localizedError("status.not_found"),
	statuspage.ErrConflict:                       localizedError("status.conflict"),
	statuspage.ErrLimit:                          localizedError("status.limit"),
	repository.ErrActivityInput:                  localizedError("activity.input"),
	repository.ErrIntegrationConflict:            localizedError("integration.conflict"),
	integrationservice.ErrIntegrationInput:       localizedError("integration.input"),
	integrationservice.ErrCredentialsUnavailable: localizedError("integration.credentials"),
	service.ErrSparkPrune:                        localizedError("spark.prune"),
	repository.ErrAccessDenied:                   localizedError("access.denied"),
	repository.ErrAccessInput:                    localizedError("access.invalid"),
	repository.ErrEmailRequired:                  localizedError("account.email"),
	repository.ErrAccessConflict:                 localizedError("access.conflict"),
	repository.ErrScheduleChanged:                localizedError("schedule.changed"),
	repository.ErrAccessNotFound:                 localizedError("access.not_found"),
	repository.ErrLastAdmin:                      localizedError("account.last_admin"),
	service.ErrAuthRate:                          localizedError("auth.rate"),
	service.ErrMFACode:                           localizedError("auth.code"),
	repository.ErrMFARequired:                    localizedError("auth.mfa_required"),
	service.ErrSparkNotFound:                     localizedError("spark.not_found"),
	service.ErrServerNotFound:                    localizedError("server.not_found"),
	service.ErrEmberNotFound:                     localizedError("ember.not_found"),
	repository.ErrNotificationNotFound:           localizedError("notification.not_found"),
	repository.ErrIntegrationNotFound:            localizedError("integration.not_found"),
	repository.ErrIntegrationDisabled:            localizedError("integration.disabled"),
	repository.ErrLogAlertNotFound:               localizedError("log_alert.not_found"),
	repository.ErrJobActive:                      localizedError("job.active"),
	repository.ErrJobState:                       localizedError("job.state"),
	repository.ErrServerDeleting:                 localizedError("server.deleting"),
	repository.ErrSparkInUse:                     localizedError("spark.in_use"),
	repository.ErrSparkArchives:                  localizedError("spark.archives"),
	repository.ErrEmberInUse:                     localizedError("ember.in_use"),
	service.ErrServerActive:                      localizedError("server.active"),
	service.ErrDeploymentUnavailable:             localizedError("server.delivery_unavailable"),
	service.ErrInvalidServer:                     localizedError("server.invalid"),
	service.ErrInvalidEmber:                      localizedError("ember.invalid"),
	service.ErrInvalidSpark:                      localizedError("spark.invalid_name"),
	service.ErrInvalidDescription:                localizedError("spark.invalid_description"),
	service.ErrEmptySparkUpdate:                  localizedError("spark.empty_update"),
	service.ErrInvalidSettings:                   localizedError("spark.invalid_settings"),
	service.ErrSparkConflict:                     localizedError("spark.conflict"),
	service.ErrSparkReservations:                 localizedError("spark.reservations"),
	service.ErrSparkReinstall:                    localizedError("spark.reinstall"),
	service.ErrSparkUpdate:                       localizedError("spark.update"),
	repository.ErrServerPlacement:                localizedError("server.placement"),
	repository.ErrServerNameConflict:             localizedError("server.name_conflict"),
	repository.ErrServerConflict:                 localizedError("server.conflict"),
	repository.ErrResourceHistoryPending:         localizedError("history.pending"),
	service.ErrResourceHistoryInput:              localizedError("history.invalid"),
}

// exactCatalogError recognizes a domain error by identity, never by its wording.
func exactCatalogError(err error) (errorText, bool) {
	if err == nil || !reflect.ValueOf(err).Comparable() {
		return errorText{}, false
	}

	text, ok := knownErrors[err]

	return text, ok
}

// catalogError walks from the most specific cause to its category. A batch of
// reservation conflicts has one general code and keeps its full list of details.
func catalogError(err error) (errorText, bool) {
	for err != nil {
		// Look up this exact node before following its cause (a duplicate name
		// also satisfies errors.Is(..., ErrServerConflict)).
		if text, ok := exactCatalogError(err); ok {
			return text, true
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

func credentialRequirements(t locale.Translator) string {
	rules := []string{t.Text("password.minimum", limits.PasswordMin)}
	if limits.PasswordRequireUppercase {
		rules = append(rules, t.Text("password.uppercase"))
	}

	if limits.PasswordRequireLowercase {
		rules = append(rules, t.Text("password.lowercase"))
	}

	if limits.PasswordRequireNumber {
		rules = append(rules, t.Text("password.number"))
	}

	if limits.PasswordRequireSymbol {
		rules = append(rules, t.Text("password.symbol"))
	}

	if slices.Contains(rules, "") {
		return ""
	}

	return t.Text("auth.input", limits.UsernameMin, limits.UsernameMax, strings.Join(rules, ", "))
}

// Translate only authored error templates; never interpret an arbitrary agent or
// user string as a translation key. Joined reservation errors keep each reason.
func localizedDetail(t locale.Translator, err error) string {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var parts []string

		for _, cause := range joined.Unwrap() {
			part := localizedDetail(t, cause)
			if part == "" {
				return ""
			}

			parts = append(parts, part)
		}

		return strings.Join(parts, "\n")
	}

	if detail := t.Validation(err); detail != "" {
		return detail
	}

	if m, ok := exactCatalogError(err); ok {
		return m.render(t)
	}

	return ""
}

func writeValidation(w http.ResponseWriter, code string, err error) {
	writeMessage(w, http.StatusBadRequest, errorText{code: code, detail: err, fallback: err.Error()}, nil)
}

func responseLocale(w http.ResponseWriter) locale.Translator {
	if lw := languageResponse(w); lw != nil {
		return lw.selected
	}

	return locale.For(locale.English)
}

func (m errorText) presentation(t locale.Translator) (string, string) {
	if text := m.render(t); text != "" {
		return text, t.Language()
	}

	en := locale.For(locale.English)
	if text := m.render(en); text != "" {
		return text, locale.English
	}

	return en.Text("internal"), locale.English
}

func writeMessage(w http.ResponseWriter, status int, m errorText, fields map[string]any) {
	text, lang := m.presentation(responseLocale(w))

	w.Header().Set("Content-Language", lang)
	w.Header().Add("Vary", "Accept-Language")

	if fields == nil {
		fields = map[string]any{}
	}

	fields["error"], fields["code"] = text, m.code
	writeJSON(w, status, fields)
}
