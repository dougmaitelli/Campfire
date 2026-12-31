package database

import (
	"time"

	"campfire/internal/shared/model"
)

// GameEvent is immutable game activity. Its identity is scoped to one server.
type GameEvent struct {
	ID         int64          `gorm:"primaryKey;autoIncrement;index:idx_game_events_server_receipt,priority:2;index:idx_game_events_server_type,priority:3" json:"id"`
	ServerID   string         `gorm:"type:text;not null;uniqueIndex:uidx_game_events_server_event,priority:1;index:idx_game_events_server_type,priority:1;index:idx_game_events_server_receipt,priority:1;index:idx_game_events_server_time,priority:1" json:"server_id"`
	Server     Server         `gorm:"foreignKey:ServerID;constraint:OnDelete:CASCADE" json:"-"`
	SparkID    string         `gorm:"type:text;not null" json:"spark_id"`
	EventID    string         `gorm:"type:text;not null;uniqueIndex:uidx_game_events_server_event,priority:2" json:"event_id"`
	Type       string         `gorm:"type:text;not null;index:idx_game_events_server_type,priority:2" json:"type"`
	Title      string         `gorm:"type:text;not null" json:"title"`
	OccurredAt time.Time      `gorm:"not null;index:idx_game_events_server_time,priority:2" json:"occurred_at"`
	ReceivedAt int64          `gorm:"not null;index" json:"received_at"`
	Data       map[string]any `gorm:"serializer:json;type:text" json:"data"`
	// FieldLabels is populated from the current dictionary when reading history.
	FieldLabels model.GameFieldLabels `gorm:"-" json:"field_labels,omitempty"`
	Attachments []GameMedia           `gorm:"foreignKey:GameEventID;constraint:OnDelete:CASCADE" json:"attachments,omitempty"`
}

// GameIntegrationRegistration persists publisher metadata independently of event retention.
type GameIntegrationRegistration struct {
	ServerID   string                 `gorm:"primaryKey;type:text"`
	Server     Server                 `gorm:"foreignKey:ServerID;constraint:OnDelete:CASCADE"`
	Revision   int64                  `gorm:"not null"`
	Definition model.GameRegistration `gorm:"serializer:json;type:text;not null"`
}

// GameEventFieldLabel stores the latest publisher label within one event type.
// Retention removes legacy definitions after their last referring event is removed;
// registered definitions remain until the manifest is replaced or the server deleted.
type GameEventFieldLabel struct {
	ServerID  string `gorm:"primaryKey;type:text"`
	Server    Server `gorm:"foreignKey:ServerID;constraint:OnDelete:CASCADE"`
	EventType string `gorm:"primaryKey;type:text"`
	FieldKey  string `gorm:"primaryKey;type:text"`
	Label     string `gorm:"type:text;not null"`
}
