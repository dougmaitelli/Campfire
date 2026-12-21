package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
	"campfire/internal/campfire/service/delivery"
	"campfire/internal/shared/model"
)

// Start uses dedicated plugin slots outside notification dispatch. A durable lease
// limits each installation to one invocation, including across panel processes.
func (s *PluginService) Start(ctx context.Context) {
	if dir, err := s.modules.Lock(); err == nil {
		s.releaseSecrets(dir)
	} else {
		slog.Warn("could not start plugin credential cleanup")
	}

	ctx, s.cancel = context.WithCancel(ctx)
	for range 2 {
		s.wg.Go(func() { delivery.RunSlot(ctx, "plugins", time.Second, s.deliverPlugin) })
	}
}

// Close interrupts active modules and waits for their delivery outcomes.
func (s *PluginService) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}

func (s *PluginService) deliverPlugin(ctx context.Context) (bool, error) {
	work, progressed, err := s.store.Claim(ctx)
	if err != nil || work == nil {
		return progressed, err
	}

	result := repository.PluginResult{State: plugins.RunDelivered}
	err = s.invoke(ctx, *work, &result)

	switch {
	case errors.Is(err, pluginruntime.ErrUnsafeRetry):
		result.State, result.Message = plugins.RunFailed, plugins.RequestFailed
	case errors.Is(err, plugins.ErrConflict), errors.Is(err, plugins.ErrNotFound):
		result.State = plugins.RunCancelled
	case err != nil && ctx.Err() != nil:
		// Preserve the lease for restart recovery. Only work that never reached
		// the durable send marker may be executed automatically after shutdown.
		return true, nil
	case err != nil:
		result.State, result.Message = plugins.RunFailed, "plugin.execution_failed"
		if errors.Is(err, plugins.ErrModuleUnavailable) {
			result.Message = "plugin.module_unavailable"
		} else if errors.Is(err, plugins.ErrUnavailable) {
			result.Message = "plugin.credentials_unavailable"
		} else if errors.Is(err, pluginruntime.ErrRetry) {
			result.Message, result.Retry = "plugin.temporary_failure", true
		}
	}

	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	_, err = s.store.Finish(finish, *work, result)
	if errors.Is(err, plugins.ErrConflict) || errors.Is(err, plugins.ErrNotFound) {
		// Disable/removal already fenced and recorded this attempt.
		return true, nil
	}

	return true, err
}

func (s *PluginService) invoke(ctx context.Context, w plugins.Work, result *repository.PluginResult) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)

	s.mu.Lock()
	s.active[w.Lease] = cancel
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.active, w.Lease)
		s.mu.Unlock()
	}()

	item, values, err := s.invocationSettings(ctx, w)
	if err != nil {
		return err
	}

	module, err := s.modules.Read(w.PluginID, item.Digest, item.ModuleDigest)
	if err != nil {
		return err
	}

	server, err := s.serverInfo(ctx, w.ServerID, item.Manifest)
	if err != nil {
		return err
	}

	in := pluginruntime.Invocation{Manifest: item.Manifest, Trigger: w.Trigger, Settings: values, Server: server}

	if item.Manifest.Allows(plugins.PermissionNotificationsSend) {
		in.Notify = func(n plugins.Notice) { result.Notice = &n }
	}

	if item.Manifest.AllowsServerActions() {
		in.ServerAction = func(action model.ServerAction) { result.ServerAction = action }
	}

	if item.Manifest.Allows(plugins.PermissionStorage) {
		in.Get = func(key string) ([]byte, error) { return s.store.GetValue(ctx, w, key) }
		in.Put = func(key string, value []byte) error { return s.store.PutValue(ctx, w, key, value) }
	}

	if item.Manifest.Allows(plugins.PermissionHTTP) {
		in.BeforeSend = func() error { return s.store.BeforeSend(ctx, w) }
	}

	return pluginruntime.Execute(ctx, module, in)
}
