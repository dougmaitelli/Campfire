package api

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

type auditMode uint8

const (
	auditNormal auditMode = iota
	auditQuiet
	auditFiles
	auditDownload
)

// The mux exposes this declaration even when authentication rejects the
// request before the registered handler runs.
type auditedRoute struct {
	http.Handler
	action audit.Action
	mode   auditMode
}

type auditRequestKey struct{}
type auditRequest struct {
	event                            *database.AuditEvent
	activity                         *service.ActivityService
	started, quiet, downloadComplete bool
}

func requestAuditEvent(r *http.Request) *database.AuditEvent {
	if state, ok := r.Context().Value(auditRequestKey{}).(*auditRequest); ok {
		return state.event
	}

	return nil
}

func auditTarget(r *http.Request, target string) {
	if event := requestAuditEvent(r); event != nil {
		event.Target = target
	}
}

// Only body-dispatched routes refine their action, after decoding a known operation.
func auditOperation(r *http.Request, action audit.Action) {
	if event := requestAuditEvent(r); event != nil {
		event.Action = action
	}
}

func auditActor(r *http.Request, principal service.Principal) {
	if event := requestAuditEvent(r); event != nil {
		if principal.UserID != 0 {
			event.UserID = &principal.UserID
		}

		event.Username = principal.Username
		event.APITokenID = principal.APITokenID
	}
}

func (s *auditRequest) begin(r *http.Request) error {
	if s.started {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()

	if err := s.activity.Store.BeginAudit(ctx, s.event); err != nil {
		return err
	}

	s.started = true

	return nil
}

func auditFileRequest(w http.ResponseWriter, r *http.Request, operation model.FileOperation) bool {
	state, ok := r.Context().Value(auditRequestKey{}).(*auditRequest)
	if !ok {
		return true
	}

	state.quiet = routineFileOperation(operation)

	action := string(operation)
	if accessperm.File(operation) == "" {
		action = "invalid"
	}

	state.event.Action = audit.ResourceAction("server.files", action)

	if !state.quiet {
		if err := state.begin(r); err != nil {
			writeMessage(w, http.StatusServiceUnavailable, auditUnavailable, nil)
			return false
		}
	}

	return true
}

func routineFileOperation(operation model.FileOperation) bool {
	switch operation {
	// A standalone public read.chunk is still a data read: unlike internal
	// download chunks, it has no enclosing audited transfer.
	case model.FileOperationDiskUsage, model.FileOperationChecksum, model.FileOperationArchiveBrowse, model.FileOperationSearch, model.FileOperationList, model.FileOperationStat, model.FileOperationUploadChunk, model.FileOperationCompressStatus, model.FileOperationExtractStatus:
		return true
	}

	return false
}

func auditDownloadComplete(r *http.Request) {
	if state, ok := r.Context().Value(auditRequestKey{}).(*auditRequest); ok {
		state.downloadComplete = true
	}
}

// Only named resource identifiers are retained; upload/session tokens are never targets.
func auditRouteTarget(r *http.Request, pattern, target string) string {
	route := strings.Split(strings.TrimPrefix(strings.TrimPrefix(pattern, r.Method+" "), "/"), "/")

	parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if len(route) != len(parts) {
		return target
	}

	for i, part := range route {
		label := ""

		switch part {
		case "{id}":
			if strings.Contains(pattern, "/plugins/{id}") && !strings.HasSuffix(pattern, "/actions/{actionID}") {
				id, err := url.PathUnescape(parts[i])
				if err == nil && safeAuditIdentifier(id) != "" {
					target = "plugin:" + id
				}
			}
		case "{run}":
			label = "run"
		case "{grantID}":
			label = "grant"
		case "{userID}":
			if strings.HasPrefix(target, "server:") {
				label = "user"
			}
		case "{name}":
			if strings.Contains(pattern, "/backups/") {
				label = "backup"
			}
		}

		if label == "" {
			continue
		}

		value, err := url.PathUnescape(parts[i])
		if err == nil && safeAuditIdentifier(value) != "" {
			target += " " + label + ":" + value
		}
	}

	return target
}

// Keep route parameters out of pending rows. Accepted runs set their own
// target; for rejections, only retain identifiers confirmed by the catalog.
func (a *API) auditPluginRun(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		next(w, r)

		event := requestAuditEvent(r)
		if event == nil || strings.HasPrefix(event.Target, "plugin:") {
			return
		}

		id, server := r.PathValue("pluginID"), r.PathValue("id")
		if id == "" {
			if !currentUser(r).CanManagePlugins() {
				return
			}

			id, server = server, ""
		}

		if safeAuditIdentifier(id) == "" {
			return
		}

		target, err := a.activity.Store.PluginRunAuditTarget(r.Context(), id, server, r.PathValue("actionID"))
		if err != nil {
			slog.Error("resolve rejected plugin run audit target", "id", event.ID, "error", err)
			return
		}

		if target != "" {
			event.Target = target
		}
	}
}

func auditGrantTarget(r *http.Request, kind string, input service.AccessGrantInput) {
	target := kind + ":" + r.PathValue("id")
	if name := safeAuditIdentifier(strings.ToLower(strings.TrimSpace(input.Username))); name != "" {
		target += " username:" + name
	}

	if input.RoleID != nil {
		target += " role:" + strconv.FormatInt(*input.RoleID, 10)
	}

	target += " access_role:" + strconv.FormatInt(input.AccessRoleID, 10)
	auditTarget(r, target)
}

func safeAuditIdentifier(value string) string {
	if value == "" || len(value) > 128 || strings.IndexFunc(value, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.@", r)
	}) != -1 {
		return ""
	}

	return value
}

type auditWriter struct {
	http.ResponseWriter
	status     int
	writeError error
}

func (w *auditWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *auditWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}

	n, err := w.ResponseWriter.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}

	if err != nil {
		w.writeError = err
	}

	return n, err
}

func (w *auditWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (a *API) auditRequests(mux *http.ServeMux, next http.Handler) http.Handler {
	if a.activity == nil {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler, pattern := mux.Handler(r)

		route, matched := handler.(auditedRoute)
		if !matched && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			route.action = "request.unmatched"
		}

		if route.action == "" || route.mode == auditDownload && r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}

		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		target := "api"

		if matched && len(parts) >= 3 {
			for _, kind := range []string{"servers", "sparks", "embers", "users", "roles", "schedules", "auth", "executions", "tokens", "backups", "status-pages"} {
				if parts[2] == kind {
					target = strings.TrimSuffix(kind, "s")
				}
			}
		}

		if len(parts) >= 4 && target != "auth" && target != "api" && len(parts[3]) <= 128 && strings.IndexFunc(parts[3], func(r rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-", r)
		}) == -1 {
			target += ":" + parts[3]
		}

		target = auditRouteTarget(r, pattern, target)
		event := database.AuditEvent{ID: rand.Text(), Action: route.action, Target: target, Outcome: audit.Pending, CreatedAt: a.now().Unix()}

		state := &auditRequest{event: &event, activity: a.activity, quiet: route.mode == auditQuiet || route.mode == auditFiles}
		if !state.quiet {
			if err := state.begin(r); err != nil {
				writeMessage(w, http.StatusServiceUnavailable, auditUnavailable, nil)
				return
			}
		}

		recorder := &auditWriter{ResponseWriter: w}
		complete := false

		defer func() {
			event.Status = recorder.status
			if event.Status == 0 {
				event.Status = http.StatusOK
			}

			if !complete {
				event.Outcome = audit.Interrupted
				event.Status = http.StatusInternalServerError
			} else if event.Outcome == audit.Pending {
				if recorder.writeError != nil || route.mode == auditDownload && event.Status < 400 && (!state.downloadComplete || r.Context().Err() != nil) {
					event.Outcome = audit.Interrupted
				} else if event.Status >= 400 {
					event.Outcome = audit.Failed
				} else if event.Status == http.StatusAccepted {
					event.Outcome = audit.Accepted
				} else {
					event.Outcome = audit.Succeeded
				}
			}

			if state.quiet && event.Outcome == audit.Succeeded {
				return
			}

			if !state.started {
				if err := state.begin(r); err != nil {
					slog.Error("record failed audit request", "id", event.ID, "error", err)
					return
				}
			}

			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
			defer cancel()

			if err := a.activity.Store.FinishAudit(ctx, event); err != nil {
				slog.Error("finish audit event", "id", event.ID, "error", err)
			}
		}()

		ctx := context.WithValue(r.Context(), auditRequestKey{}, state)
		next.ServeHTTP(recorder, r.WithContext(ctx))

		complete = true
	})
}
