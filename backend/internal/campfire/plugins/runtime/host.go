package runtime

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Invocation contains only values and operations scoped to one execution.
type Invocation struct {
	Manifest     plugins.Manifest
	Trigger      plugins.Trigger
	Settings     map[string]string
	Server       ServerInfo
	Get          func(string) ([]byte, error)
	Put          func(string, []byte) error
	BeforeSend   func() error
	Notify       func(plugins.Notice)
	ServerAction func(model.ServerAction)
}

var serverActions = [...]model.ServerAction{
	model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup,
}

func (s *sandbox) bindHost(ctx context.Context, r wazero.Runtime) error {
	host := r.NewHostModuleBuilder("campfire")
	host.NewFunctionBuilder().WithFunc(s.read).Export("read")

	if s.Manifest.Allows(plugins.PermissionStorage) {
		host.NewFunctionBuilder().WithFunc(s.put).Export("put")
	}

	if s.Manifest.Allows(plugins.PermissionHTTP) {
		host.NewFunctionBuilder().WithFunc(s.header).Export("header")
		host.NewFunctionBuilder().WithFunc(s.http).Export("http")
	}

	if s.Manifest.Allows(plugins.PermissionNotificationsSend) {
		host.NewFunctionBuilder().WithFunc(s.notify).Export("notify")
	}

	// Bind the operation at link time. The guest supplies neither an action
	// argument nor a target server, and cannot import unapproved operations.
	for _, action := range serverActions {
		if s.Manifest.Allows(plugins.ServerActionPermission(action)) {
			host.NewFunctionBuilder().WithFunc(func(ctx context.Context) int32 {
				return s.stageServerAction(ctx, action)
			}).Export("server_" + string(action))
		}
	}

	_, err := host.Instantiate(ctx)

	return err
}

// A revoked capability ends the invocation, not just the host call. Wazero
// traps the panic at handle.Call. Preserve earlier provider failures.
func (s *sandbox) capabilityFailed(err error) bool {
	if err == nil {
		return false
	}

	switch {
	case errors.Is(err, plugins.ErrStorageCommitUnknown):
		// A possible write makes even earlier provider failures unsafe to replay.
		s.hostErr = ErrUnsafeRetry
		panic(ErrUnsafeRetry)
	case errors.Is(err, plugins.ErrConflict):
		err = plugins.ErrConflict
	case errors.Is(err, plugins.ErrNotFound):
		err = plugins.ErrNotFound
	default:
		return true
	}

	if s.hostErr == nil {
		s.hostErr = err
	}

	panic(err)
}

func (s *sandbox) read(ctx context.Context, mod api.Module, keyPtr, keyLen, outPtr, outCap uint32) int32 {
	if ctx.Err() != nil || s.reads >= 256 || keyLen == 0 || keyLen > 136 {
		return -2
	}

	s.reads++
	mem := mod.Memory()

	key, ok := mem.Read(keyPtr, keyLen)
	if !ok || !utf8.Valid(key) {
		return -2
	}

	out, ok := mem.Read(outPtr, outCap)
	if !ok {
		return -2
	}

	name := string(key)
	prefix, field, _ := strings.Cut(name, ".")

	switch prefix {
	case "server":
		return s.readServer(field, out)
	case "setting":
		for _, setting := range s.Manifest.Settings {
			if setting.Key == field {
				if value, ok := s.Settings[field]; ok {
					return readText(out, value)
				}

				break
			}
		}

		return -1
	case "storage":
		if !s.Manifest.Allows(plugins.PermissionStorage) || s.Get == nil || len(field) == 0 || len(field) > 128 {
			return -2
		}

		data, err := s.Get(field)
		if s.capabilityFailed(err) {
			return -2
		}

		if data == nil {
			return -1
		}

		return readBytes(out, data)
	default:
		n, ok := s.Trigger.ReadInput(name, out)
		if !ok {
			return -2
		}

		return int32(n)
	}
}

func readText(out []byte, value string) int32 {
	if len(value) <= len(out) {
		copy(out, value)
	}

	return int32(len(value))
}

func readBytes(out, data []byte) int32 {
	if len(data) <= len(out) {
		copy(out, data)
	}

	return int32(len(data))
}

// A rejected call invalidates the invocation even if the guest ignores it.
func (s *sandbox) notify(ctx context.Context, mod api.Module, titlePtr, titleLen, bodyPtr, bodyLen uint32) int32 {
	if s.hostErr != nil {
		return -2
	}

	s.hostErr = ErrFailed
	if ctx.Err() != nil || s.Notify == nil || s.notice.Title != "" || titleLen > plugins.MaxNoticeTitleBytes || bodyLen > plugins.MaxNoticeBodyBytes {
		return -2
	}

	mem := mod.Memory()

	title, ok := mem.Read(titlePtr, titleLen)
	if !ok {
		return -2
	}

	body, ok := mem.Read(bodyPtr, bodyLen)
	if !ok {
		return -2
	}

	notice := plugins.Notice{Title: string(title), Body: string(body)}
	if !notice.Valid() {
		return -2
	}

	s.notice = notice
	s.hostErr = nil

	return 0
}

func (s *sandbox) stageServerAction(ctx context.Context, action model.ServerAction) int32 {
	if s.hostErr != nil {
		return -2
	}

	if ctx.Err() != nil || s.ServerAction == nil || s.action != "" {
		s.hostErr = ErrFailed
		return -2
	}

	s.action = action

	return 0
}

func (s *sandbox) put(ctx context.Context, mod api.Module, keyPtr, keyLen, valuePtr, valueLen uint32) int32 {
	if ctx.Err() != nil || s.puts >= 32 || s.Put == nil || keyLen == 0 || keyLen > 128 || valueLen > 64<<10 {
		return -1
	}

	s.puts++

	key, ok := mod.Memory().Read(keyPtr, keyLen)
	if !ok || !utf8.Valid(key) {
		return -1
	}

	value, ok := mod.Memory().Read(valuePtr, valueLen)
	if !ok || s.capabilityFailed(s.Put(string(key), value)) {
		return -1
	}

	s.wrote = true

	return 0
}
