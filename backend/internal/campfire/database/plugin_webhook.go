package database

// PluginWebhookReceipt deliberately has no foreign key to an installation or
// run. Removal, reinstall and history trimming must not reopen the replay window.
type PluginWebhookReceipt struct {
	PluginID   string `gorm:"type:text;primaryKey;index:idx_plugin_webhook_receipts_rate,priority:1"`
	DeliveryID string `gorm:"type:text;primaryKey"`
	AcceptedAt int64  `gorm:"not null;index;index:idx_plugin_webhook_receipts_rate,priority:2"`
}
