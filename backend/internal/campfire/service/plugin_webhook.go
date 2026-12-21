package service

import (
	"context"
	"time"

	"campfire/internal/campfire/plugins"
)

// Webhook authenticates an external sender without granting a panel principal.
func (s *PluginService) Webhook(ctx context.Context, req *plugins.WebhookRequest) error {
	if !req.ValidHeaders(time.Now().Unix()) {
		return plugins.ErrConflict
	}

	generation, ref, err := s.store.WebhookKey(ctx, req.PluginID, req.ServerID)
	if err != nil {
		return err
	}

	secret, err := s.secrets.Get(ref)
	if err != nil {
		return plugins.ErrUnavailable
	}

	if !req.Authentic(secret) {
		return plugins.ErrConflict
	}

	return s.store.EnqueueWebhook(ctx, req, generation)
}
