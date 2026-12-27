package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
)

// Panel errors are matched in order, including for joined causes. The module
// error wraps ErrUnavailable and must win. Public webhooks use bare statuses
// with a different conflict and queue policy.
var pluginErrors = []struct {
	target  error
	status  int
	message errorText
}{
	// Preserve existing wire codes for the versioned login endpoints.
	{service.ErrLoginSelection, http.StatusBadRequest, localizedError("plugin.invalid")},
	{service.ErrLoginChanged, http.StatusConflict, localizedError("plugin.conflict")},
	{service.ErrLoginNotFound, http.StatusNotFound, localizedError("plugin.not_found")},
	{service.ErrLoginUnavailable, http.StatusServiceUnavailable, localizedError("plugin.unavailable")},
	{plugins.ErrInvalid, http.StatusBadRequest, localizedError("plugin.invalid")},
	{plugins.ErrScope, http.StatusBadRequest, localizedError("plugin.scope_unavailable")},
	{plugins.ErrQueueFull, http.StatusConflict, localizedError("plugin.queue_full")},
	{plugins.ErrManualLimit, http.StatusTooManyRequests, localizedError("plugin.manual_limit")},
	{plugins.ErrRevision, http.StatusPreconditionFailed, localizedError("plugin.conflict")},
	{plugins.ErrConflict, http.StatusConflict, localizedError("plugin.conflict")},
	{plugins.ErrNotFound, http.StatusNotFound, localizedError("plugin.not_found")},
	{plugins.ErrModuleUnavailable, http.StatusServiceUnavailable, localizedError("plugin.module_unavailable")},
	{plugins.ErrUnavailable, http.StatusServiceUnavailable, localizedError("plugin.unavailable")},
	{plugins.ErrUpdateBusy, http.StatusServiceUnavailable, localizedError("plugin.update_busy")},
	{plugins.ErrUpdateTimeout, http.StatusGatewayTimeout, localizedError("plugin.update_timeout")},
}

// WithPlugins enables management of panel-local plugins.
func (a *API) WithPlugins(s *service.PluginService) *API {
	a.plugins = s
	a.pluginUploads = make(chan struct{}, 2)
	a.pageLoads = make(chan struct{}, 4)

	return a
}

func (a *API) pluginAdmin(next http.HandlerFunc) http.HandlerFunc {
	handle := a.pluginRequest(next)

	return func(w http.ResponseWriter, r *http.Request) {
		p := currentUser(r)
		if !p.CanManagePlugins() {
			writeError(w, repository.ErrAccessDenied)
			return
		}

		handle(w, r)
	}
}

func (a *API) pluginRequest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		if a.plugins == nil {
			writeError(w, plugins.ErrUnavailable)
			return
		}

		if r.PathValue("id") != "" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			revision, ok := ifMatchRevision(r)
			if !ok {
				writeMessage(w, http.StatusBadRequest, localizedError("request.invalid_if_match"), nil)
				return
			}

			if revision == "" {
				writeMessage(w, http.StatusPreconditionRequired, localizedError("request.if_match_required"), nil)
				return
			}
		}

		next(w, r)
	}
}

// pluginRequest validates the tag before any mutation handler reads the body.
func pluginMatch(r *http.Request) string {
	tag := r.Header.Get("If-Match")
	return tag[1 : len(tag)-1]
}

func pluginDiagnostic(w http.ResponseWriter, key string) string {
	if key == "" {
		return ""
	}

	if text := responseLocale(w).Text(key); text != "" {
		return text
	}

	return locale.For(locale.English).Text(key)
}

func (a *API) listPlugins(w http.ResponseWriter, r *http.Request) {
	items, err := a.plugins.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}

	for i := range items {
		items[i].Error = pluginDiagnostic(w, items[i].Error)
	}

	writeJSON(w, http.StatusOK, items)
}

func (a *API) pluginActions(w http.ResponseWriter, r *http.Request) {
	server := r.URL.Query().Get("server_id")
	if server == "" {
		writeError(w, plugins.ErrInvalid)
		return
	}

	items, err := a.plugins.Actions(r.Context(), server)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, items)
}

func (a *API) serverPluginActions(w http.ResponseWriter, r *http.Request) {
	items, err := a.plugins.ManualActions(r.Context(), currentUser(r), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, items)
}

func (a *API) runServerPluginAction(w http.ResponseWriter, r *http.Request) {
	a.queuePluginAction(w, r, r.PathValue("pluginID"), r.PathValue("id"))
}

func (a *API) runPluginAction(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ServerID string `json:"server_id"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	if input.ServerID == "" {
		writeError(w, plugins.ErrInvalid)
		return
	}

	a.queuePluginAction(w, r, r.PathValue("id"), input.ServerID)
}

func (a *API) queuePluginAction(w http.ResponseWriter, r *http.Request, id, serverID string) {
	action := r.PathValue("actionID")

	runID, err := a.plugins.RunAction(r.Context(), currentUser(r), id, pluginMatch(r), serverID, action)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "plugin:"+id+" action:"+action+" server:"+serverID+" run:"+runID)
	w.WriteHeader(http.StatusAccepted)
}

func (a *API) writePluginView(w http.ResponseWriter, status int, item plugins.View) {
	if item.Manifest.AuthProvider != nil {
		item.AuthCallbackURL = service.PluginLoginCallbackURL(a.origin.URL, item.Manifest.ID)
	}

	item.Error = pluginDiagnostic(w, item.Error)
	writeJSON(w, status, item)
}

func (a *API) getPlugin(w http.ResponseWriter, r *http.Request) {
	item, err := a.plugins.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	a.writePluginView(w, http.StatusOK, item)
}

const pluginTransferTimeout = 2 * time.Minute

// Bound the entire upload, including slow request bodies, before allocating
// any package buffers. Preview, installation and replacement share the limit.
func (a *API) pluginUpload(next func(http.ResponseWriter, *http.Request, []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case a.pluginUploads <- struct{}{}:
			defer func() { <-a.pluginUploads }()
		default:
			writeError(w, plugins.ErrUnavailable)
			return
		}

		if data, ok := readPluginPackage(w, r); ok {
			next(w, r, data)
		}
	}
}

func writePluginTooLarge(w http.ResponseWriter) {
	writeMessage(w, http.StatusRequestEntityTooLarge, localizedError("plugin.too_large"), nil)
}

func readPluginPackage(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > plugins.MaxPackageBytes {
		writePluginTooLarge(w)
		return nil, false
	}

	// Leave time for package validation and a response even if the body
	// consumes the entire upload window.
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(pluginTransferTimeout)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline.Add(30 * time.Second))

	var data bytes.Buffer
	if r.ContentLength > 0 {
		// ReadFrom needs MinRead free bytes for the final EOF check.
		data.Grow(int(r.ContentLength) + bytes.MinRead)
	}

	if _, err := data.ReadFrom(http.MaxBytesReader(w, r.Body, plugins.MaxPackageBytes)); err != nil {
		var (
			tooLarge  *http.MaxBytesError
			transport net.Error
		)

		switch {
		case errors.As(err, &tooLarge):
			writePluginTooLarge(w)
		case errors.As(err, &transport) && transport.Timeout():
			writeMessage(w, http.StatusRequestTimeout, localizedError("plugin.upload_timeout"), nil)
		default:
			writeError(w, plugins.ErrInvalid)
		}

		return nil, false
	}

	return data.Bytes(), true
}

func (a *API) previewPlugin(w http.ResponseWriter, r *http.Request, data []byte) {
	manifest, err := a.plugins.Preview(r.Context(), data)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, manifest)
}

func (a *API) installPlugin(w http.ResponseWriter, r *http.Request, data []byte) {
	item, err := a.plugins.Install(r.Context(), data)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "plugin:"+item.Manifest.ID)
	a.writePluginView(w, http.StatusCreated, item)
}

func (a *API) updatePlugin(w http.ResponseWriter, r *http.Request, data []byte) {
	item, err := a.plugins.Update(r.Context(), r.PathValue("id"), pluginMatch(r), data)
	if err != nil {
		writeError(w, err)
		return
	}

	a.writePluginView(w, http.StatusOK, item)
}

type pluginConfiguration struct {
	Digest string `json:"digest"`
	// A JSON null must not be decoded as an empty string: that deletes a secret.
	Settings  map[string]*string `json:"settings"`
	ServerIDs []string           `json:"server_ids"`
	Automatic *bool              `json:"automatic,omitempty"`
}

// UnmarshalJSON receives syntactically valid JSON. Check the original bytes
// before encoding/json silently replaces malformed credential text with U+FFFD.
func (c *pluginConfiguration) UnmarshalJSON(data []byte) error {
	if !utf8.Valid(data) || !validPluginEscapes(data) {
		return plugins.ErrInvalid
	}

	type config pluginConfiguration

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	return decoder.Decode((*config)(c))
}

func validPluginEscapes(data []byte) bool {
	for {
		i := bytes.IndexByte(data, '\\')
		if i < 0 {
			return true
		}

		if data[i+1] != 'u' {
			data = data[i+2:] // Skip both bytes, including an escaped backslash.
			continue
		}

		first, _ := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
		data = data[i+6:]

		if !utf16.IsSurrogate(rune(first)) {
			continue
		}

		if !bytes.HasPrefix(data, []byte(`\u`)) {
			return false
		}

		second, _ := strconv.ParseUint(string(data[2:6]), 16, 16)
		if utf16.DecodeRune(rune(first), rune(second)) == utf8.RuneError {
			return false
		}

		data = data[6:]
	}
}

func (a *API) configurePlugin(w http.ResponseWriter, r *http.Request) {
	var input pluginConfiguration
	if !decodeRequest(w, r, &input, 1<<20) {
		return
	}

	if input.Settings == nil || input.ServerIDs == nil || input.Digest == "" {
		writeError(w, plugins.ErrInvalid)
		return
	}

	settings := make(map[string]string, len(input.Settings))
	for key, value := range input.Settings {
		if value == nil {
			writeError(w, plugins.ErrInvalid)
			return
		}

		settings[key] = *value
	}

	item, err := a.plugins.Configure(r.Context(), r.PathValue("id"), pluginMatch(r), plugins.Config{
		Digest: input.Digest, Settings: settings, ServerIDs: input.ServerIDs, Automatic: input.Automatic,
	})
	if err != nil {
		writeError(w, err)
		return
	}

	a.writePluginView(w, http.StatusOK, item)
}

func (a *API) enablePlugin(w http.ResponseWriter, r *http.Request) {
	var input plugins.Approval
	if !decodeRequest(w, r, &input, 1<<20) {
		return
	}

	if input.Digest == "" || input.Permissions == nil || input.Hosts == nil {
		writeError(w, plugins.ErrInvalid)
		return
	}

	item, err := a.plugins.Enable(r.Context(), r.PathValue("id"), pluginMatch(r), input)
	if err != nil {
		writeError(w, err)
		return
	}

	a.writePluginView(w, http.StatusOK, item)
}

func pluginActionRequest(w http.ResponseWriter, r *http.Request) bool {
	var input *struct{}
	if !decodeRequest(w, r, &input, 1024) {
		return false
	}

	if input == nil {
		writeError(w, plugins.ErrInvalid)
		return false
	}

	return true
}

func (a *API) rollbackPlugin(w http.ResponseWriter, r *http.Request) {
	if !pluginActionRequest(w, r) {
		return
	}

	item, err := a.plugins.Rollback(r.Context(), r.PathValue("id"), pluginMatch(r))
	if err != nil {
		writeError(w, err)
		return
	}

	a.writePluginView(w, http.StatusOK, item)
}

func (a *API) disablePlugin(w http.ResponseWriter, r *http.Request) {
	if !pluginActionRequest(w, r) {
		return
	}

	item, err := a.plugins.Disable(r.Context(), r.PathValue("id"), pluginMatch(r))
	if err != nil {
		writeError(w, err)
		return
	}

	a.writePluginView(w, http.StatusOK, item)
}

func (a *API) removePlugin(w http.ResponseWriter, r *http.Request) {
	if err := a.plugins.Remove(r.Context(), r.PathValue("id"), pluginMatch(r)); err != nil {
		writeError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (a *API) pluginActivity(w http.ResponseWriter, r *http.Request) {
	page, ok := pageRequest(w, r)
	if !ok {
		return
	}

	items, err := a.plugins.Activity(r.Context(), r.PathValue("id"), page)
	if err != nil {
		writeError(w, err)
		return
	}

	for i := range items.Items {
		items.Items[i].Error = pluginDiagnostic(w, items.Items[i].Error)
		items.Items[i].RetryBlocked = pluginDiagnostic(w, items.Items[i].RetryBlocked)
	}

	writeJSON(w, http.StatusOK, items)
}

func pluginRunID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.PathValue("run")

	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
		writeError(w, plugins.ErrInvalid)
		return 0, false
	}

	return id, true
}

func (a *API) retryPluginRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pluginRunID(w, r)
	if !ok || !pluginActionRequest(w, r) {
		return
	}

	if err := a.plugins.Retry(r.Context(), r.PathValue("id"), id, pluginMatch(r)); err != nil {
		writeError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
