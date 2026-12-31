package database

import (
	"campfire/internal/shared/model"
	"net/netip"
)

// APIToken stores a personal automation credential. Only its creation response
// contains the secret; persistence and metadata responses never expose it.
type APIToken struct {
	ID                int64                `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID            int64                `gorm:"not null;index" json:"-"`
	User              User                 `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Hash              string               `gorm:"type:text;not null;uniqueIndex:uidx_api_tokens_hash" json:"-"`
	CredentialVersion int64                `gorm:"not null" json:"-"`
	Name              string               `gorm:"type:text;not null" json:"name"`
	Prefix            string               `gorm:"type:text;not null" json:"prefix"`
	Scopes            []model.PermissionID `gorm:"serializer:json;type:text;not null" json:"scopes"`
	CreatedAt         int64                `gorm:"not null;autoCreateTime:false" json:"created_at"`
	ExpiresAt         int64                `gorm:"not null;index" json:"expires_at"`
	AllowedIPs        []netip.Prefix       `gorm:"serializer:json;type:text" json:"allowed_ips,omitempty"`
	LastUsedAt        int64                `gorm:"not null;default:0" json:"last_used_at"`
}
