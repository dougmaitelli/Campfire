package database

import (
	"encoding/json"

	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/serverevents"

	"gorm.io/gorm"
)

// Integration stores a provider connection; credentials are referenced, not stored here.
type Integration struct {
	ID            string          `gorm:"type:text;primaryKey"`
	Provider      string          `gorm:"type:text;not null;index"`
	Name          string          `gorm:"type:text;not null"`
	Enabled       bool            `gorm:"not null;default:false"`
	Config        json.RawMessage `gorm:"serializer:json;type:text;not null"`
	CredentialRef string          `gorm:"type:text;not null;default:''" json:"-"`
	CreatedAt     int64           `gorm:"not null;autoCreateTime:false"`
	UpdatedAt     int64           `gorm:"not null;autoUpdateTime:false"`
}

// IntegrationCooldown survives changes to the work that encountered a rate
// limit. An empty destination gates every destination on this connection.
type IntegrationCooldown struct {
	IntegrationID string      `gorm:"type:text;primaryKey"`
	Integration   Integration `gorm:"foreignKey:IntegrationID;constraint:OnDelete:CASCADE"`
	DestinationID string      `gorm:"type:text;primaryKey"`
	ExpiresAt     int64       `gorm:"not null"`
}

// ServerIntegration stores subscriptions and the identity of its persistent card.
type ServerIntegration struct {
	ID            string      `gorm:"type:text;primaryKey"`
	IntegrationID string      `gorm:"type:text;not null;uniqueIndex:uidx_server_integrations_binding,priority:1"`
	Integration   Integration `gorm:"foreignKey:IntegrationID;constraint:OnDelete:CASCADE"`
	ServerID      string      `gorm:"type:text;default:null;index;uniqueIndex:uidx_server_integrations_binding,priority:2"`
	Server        Server      `gorm:"foreignKey:ServerID;constraint:OnDelete:CASCADE"`
	// A page binding survives page deletion until its Discord message has been removed.
	StatusPageID         string                      `gorm:"type:text;default:null;uniqueIndex:uidx_server_integrations_status_page_id"`
	DeletedPageTitle     string                      `gorm:"type:text;not null;default:''"`
	DestinationID        string                      `gorm:"type:text;not null;uniqueIndex:uidx_server_integrations_binding,priority:3"`
	Enabled              bool                        `gorm:"not null;default:false"`
	Subscriptions        []serverevents.Subscription `gorm:"serializer:json;type:text;not null"`
	Card                 integrations.CardSettings   `gorm:"serializer:json;type:text;not null"`
	MessageDestinationID string                      `gorm:"type:text;not null;default:''"`
	ExternalMessageID    string                      `gorm:"type:text;not null;default:''"`
	CreatedAt            int64                       `gorm:"not null;autoCreateTime:false"`
	UpdatedAt            int64                       `gorm:"not null;autoUpdateTime:false"`
}

// IntegrationMessage stores notification history, compact deduplication receipts,
// and singleton card work. Only terminal notification payloads can be compacted.
type IntegrationMessage struct {
	ID                int64                      `gorm:"primaryKey;autoIncrement;index:idx_integration_messages_retention,priority:3"`
	BindingID         string                     `gorm:"type:text;not null;uniqueIndex:uidx_integration_messages_binding_event,priority:1;index:idx_integration_messages_retention,priority:1"`
	Binding           ServerIntegration          `gorm:"foreignKey:BindingID;constraint:OnDelete:CASCADE"`
	EventID           string                     `gorm:"type:text;not null;uniqueIndex:uidx_integration_messages_binding_event,priority:2"`
	SourceKey         string                     `gorm:"type:text;not null;default:'';index"`
	Category          serverevents.Category      `gorm:"type:text;not null;index:idx_integration_messages_category_due,priority:1"`
	DestinationID     string                     `gorm:"type:text;not null"`
	Payload           json.RawMessage            `gorm:"serializer:json;type:text;not null"`
	State             notification.DeliveryState `gorm:"type:text;not null;index:idx_integration_messages_due,priority:1"`
	Attempts          int                        `gorm:"not null;default:0"`
	NextAttemptAt     int64                      `gorm:"not null;index:idx_integration_messages_due,priority:2;index:idx_integration_messages_category_due,priority:2"`
	DeliveredAt       int64                      `gorm:"not null;default:0"`
	ExternalMessageID string                     `gorm:"type:text;not null;default:''"`
	Error             string                     `gorm:"type:text;not null;default:''"`
	CreatedAt         int64                      `gorm:"not null;autoCreateTime:false;index:idx_integration_messages_retention,priority:2"`
}

func upgradeIntegrationCooldowns(tx *gorm.DB) error {
	if err := ensureTables(tx, &IntegrationCooldown{}); err != nil {
		return err
	}

	// Copy the longest outstanding limit per scope before retiring exhausted
	// work. Only the old eighth, channel-limited receipt check used the plain
	// uncertain state; earlier checks carried an individual backoff instead.
	const legacyReceiptAttempts = 8

	global := []notification.DeliveryState{integrations.MessageGlobalLimited, integrations.MessageGlobalUncertain}
	local := []notification.DeliveryState{integrations.MessageRateLimited, integrations.MessageLocalUncertain}

	if err := tx.Exec(`INSERT INTO integration_cooldowns (integration_id, destination_id, expires_at)
		SELECT b.integration_id, CASE WHEN m.state IN ? THEN '' ELSE m.destination_id END, MAX(m.next_attempt_at)
		FROM integration_messages m JOIN server_integrations b ON b.id = m.binding_id
		WHERE m.next_attempt_at > 0 AND (m.state IN ? OR m.state IN ?
			OR (m.category <> ? AND m.state = ? AND m.attempts >= ?))
		GROUP BY 1, 2
		ON CONFLICT (integration_id, destination_id) DO UPDATE SET expires_at = excluded.expires_at
		WHERE excluded.expires_at > integration_cooldowns.expires_at`,
		global, global, local, integrations.CardCategory, integrations.MessageUncertain, legacyReceiptAttempts).Error; err != nil {
		return err
	}

	exhausted := tx.Model(&IntegrationMessage{}).Where("category <> ? AND attempts >= ?", integrations.CardCategory, notification.DeliveryAttempts)
	if err := exhausted.Session(&gorm.Session{}).Where("state IN ?", []notification.DeliveryState{integrations.MessageUncertain, integrations.MessageLocalUncertain, integrations.MessageGlobalUncertain}).
		Updates(map[string]any{"state": integrations.MessageUnverified, "next_attempt_at": 0, "error": integrations.UnverifiedMessage}).Error; err != nil {
		return err
	}

	return exhausted.Where("state IN ?", []notification.DeliveryState{integrations.MessageRateLimited, integrations.MessageGlobalLimited}).
		Updates(map[string]any{"state": notification.DeliveryFailed, "next_attempt_at": 0, "error": integrations.ExhaustedMessage}).Error
}
