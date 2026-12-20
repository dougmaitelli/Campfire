package service

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"time"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
	"campfire/internal/campfire/service/integrations"
)

// Start uses dedicated slots in the integration delivery runner. A durable lease
// limits each installation to one invocation, including across panel processes.
func (s *PluginService) Start(ctx context.Context) {
	if dir, err := s.modules.Lock(); err == nil {
		s.releaseSecrets(dir)
	} else {
		slog.Warn("could not start plugin credential cleanup")
	}

	ctx, s.cancel = context.WithCancel(ctx)
	for range 2 {
		s.wg.Go(func() { integrations.RunDeliverySlot(ctx, s.deliverPlugin) })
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

	err = s.invoke(ctx, *work)
	state, message, retry := "delivered", "", false

	switch {
	case errors.Is(err, pluginruntime.ErrUncertain):
		state, message = "uncertain", "plugin.delivery_uncertain"
	case errors.Is(err, plugins.ErrConflict), errors.Is(err, plugins.ErrNotFound):
		state = "cancelled"
	case err != nil && ctx.Err() != nil:
		// Preserve the lease for restart recovery. Only work that never reached
		// the durable send marker may be executed automatically after shutdown.
		return true, nil
	case err != nil:
		state, message, retry = "failed", "plugin.execution_failed", errors.Is(err, pluginruntime.ErrRetry)
		if errors.Is(err, plugins.ErrModuleUnavailable) {
			message = "plugin.module_unavailable"
		} else if errors.Is(err, plugins.ErrUnavailable) {
			message = "plugin.credentials_unavailable"
		} else if retry {
			message = "plugin.temporary_failure"
		}
	}

	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	_, err = s.store.Finish(finish, *work, state, message, retry)
	if errors.Is(err, plugins.ErrConflict) || errors.Is(err, plugins.ErrNotFound) {
		// Disable/removal already fenced and recorded this attempt.
		return true, nil
	}

	return true, err
}

// Rotation can retire an encrypted file between reading its reference and
// opening it. Only switch to a new snapshot if the credential references changed.
func (s *PluginService) invocationSettings(ctx context.Context, w plugins.Work) (plugins.Installation, map[string]string, error) {
	item, err := s.store.Invocation(ctx, w)

	for err == nil {
		values, readErr := s.values(item)
		if !errors.Is(readErr, plugins.ErrUnavailable) {
			return item, values, readErr
		}

		previous := item.Secrets

		item, err = s.store.Invocation(ctx, w)
		if err == nil && maps.Equal(previous, item.Secrets) {
			return plugins.Installation{}, nil, readErr
		}
	}

	return plugins.Installation{}, nil, err
}

func (s *PluginService) invoke(ctx context.Context, w plugins.Work) error {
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

	in := pluginruntime.Invocation{Manifest: item.Manifest, Trigger: w.Trigger, Settings: values}
	if item.Manifest.Allows(plugins.PermissionServerRead) {
		server, err := s.deployment.Servers.Get(ctx, w.ServerID)
		if err != nil {
			return err
		}

		in.Server = pluginruntime.ServerInfo{ID: server.ID, Name: server.Name, State: string(s.deployment.CachedState(server.ID))}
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
