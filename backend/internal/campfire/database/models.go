package database

import (
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// Spark is the persistence model; ORM tags stay outside the domain model.
type Spark struct {
	ID              string                 `gorm:"type:text;primaryKey"`
	Name            string                 `gorm:"type:text;not null;uniqueIndex:uidx_sparks_name,expression:lower(name)"`
	Description     string                 `gorm:"type:text;not null;default:''"`
	Disabled        bool                   `gorm:"not null;default:false"`
	GameAddress     string                 `gorm:"type:text;not null;default:''"`
	CPULimit        float64                `gorm:"not null;default:0"`
	MemoryMB        int64                  `gorm:"not null;default:0"`
	DiskMB          int64                  `gorm:"not null;default:0"`
	PortAllocations []model.PortAllocation `gorm:"serializer:json;type:text;not null;default:'[]'"`
	// Retain RFC3339 text storage for compatibility with existing databases.
	CreatedAt           string  `gorm:"type:text;not null;autoCreateTime:false"`
	EnrollmentTokenHash *string `gorm:"type:text;uniqueIndex:uidx_sparks_enrollment_token_hash"`
	EnrollmentExpiresAt int64   `gorm:"not null;default:0"`
}

// Role defines platform or server permissions. Built-in roles cannot be changed.
type Role struct {
	ID          int64            `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string           `gorm:"type:text;not null;uniqueIndex:uidx_roles_name_scope,expression:lower(name)" json:"name"`
	Scope       model.RoleScope  `gorm:"type:text;not null;check:roles_scope,scope IN ('platform','server');uniqueIndex:uidx_roles_name_scope" json:"scope"`
	Builtin     bool             `gorm:"not null" json:"builtin"`
	Permissions []RolePermission `gorm:"foreignKey:RoleID;constraint:OnDelete:CASCADE" json:"-"`
}

// RolePermission grants one action to a role.
type RolePermission struct {
	RoleID     int64              `gorm:"primaryKey;autoIncrement:false"`
	Permission model.PermissionID `gorm:"type:text;primaryKey"`
}

// PanelRelease tracks the last acknowledged version separately from the tab
// temporarily displaying the notes. Closing a tab is not an acknowledgment.
type PanelRelease struct {
	ID         int    `gorm:"primaryKey;autoIncrement:false"`
	Version    string `gorm:"type:text;not null"`
	Viewer     string `gorm:"type:text;not null"`
	LeaseUntil int64  `gorm:"not null"`
}

// User stores a panel account with one platform role.
type User struct {
	Language          string         `gorm:"type:text;not null;default:''" json:"language"`
	ID                int64          `gorm:"primaryKey;autoIncrement" json:"id"`
	Username          string         `gorm:"type:text;not null;uniqueIndex:uidx_users_username,expression:lower(username)" json:"username"`
	Name              string         `gorm:"type:text;not null;default:''" json:"name"`
	Email             string         `gorm:"type:text;not null;default:''" json:"email"`
	OIDCLinkEmail     *string        `gorm:"column:oidc_link_email;uniqueIndex:uidx_users_oidc_link_email" json:"-"`
	Picture           string         `gorm:"type:text;not null;default:''" json:"picture"`
	OIDCNameManaged   bool           `gorm:"column:oidc_name_managed;not null;default:false" json:"oidc_name_managed"`
	OIDCEmailManaged  bool           `gorm:"column:oidc_email_managed;not null;default:false" json:"oidc_email_managed"`
	PasswordHash      string         `gorm:"type:text;not null" json:"-"`
	CredentialVersion int64          `gorm:"not null" json:"-"`
	RoleID            int64          `gorm:"not null;index" json:"role_id"`
	Role              Role           `gorm:"foreignKey:RoleID;constraint:OnDelete:RESTRICT" json:"role"`
	Disabled          bool           `gorm:"not null;default:false" json:"disabled"`
	CreatedAt         int64          `gorm:"not null;autoCreateTime" json:"created_at"`
	DeletedAt         gorm.DeletedAt `gorm:"index" json:"deleted_at"`
}

// UserSession binds a hashed session to an account and credential generation.
type UserSession struct {
	CreatedAt         int64  `gorm:"not null;default:0"`
	UserAgent         string `gorm:"type:text;not null;default:''"`
	Hash              string `gorm:"type:text;primaryKey"`
	Provider          string `gorm:"type:text;not null;default:''"`
	UserID            int64  `gorm:"not null;index"`
	User              User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	CSRF              string `gorm:"type:text;not null"`
	CredentialVersion int64  `gorm:"not null"`
	ExpiresAt         int64  `gorm:"not null;index"`
	LastSeenAt        int64  `gorm:"not null"`
	StaySignedIn      bool   `gorm:"not null;default:false"`
}

// OIDCProvider identifies the built-in provider independently of its discovery URL.
const OIDCProvider = "native:oidc"

// UserIdentity binds a provider's stable subject to one account. A zero
// CreatedAt means the link predates timestamp tracking.
type UserIdentity struct {
	Provider  string `gorm:"type:text;primaryKey;uniqueIndex:uidx_user_identities_user_provider,priority:2"`
	Subject   string `gorm:"type:text;primaryKey"`
	UserID    int64  `gorm:"not null;uniqueIndex:uidx_user_identities_user_provider,priority:1"`
	User      User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	CreatedAt int64  `gorm:"not null;autoCreateTime:false"`
}

// Server persists server configuration with pinned Spark and Ember identities.
type Server struct {
	RetainedReservation *model.ReservationSnapshot `gorm:"serializer:json;type:text"`
	RestartPolicy       model.RestartPolicy        `gorm:"type:text;not null;default:'unless-stopped'"`
	GameAddress         string                     `gorm:"type:text;not null;default:''"`
	// Durable lifecycle intent, retained only until server deletion completes.
	DeletionPending bool               `gorm:"not null;default:false"`
	ID              string             `gorm:"type:text;primaryKey"`
	OwnerUserID     *int64             `gorm:"index"`
	Owner           *User              `gorm:"foreignKey:OwnerUserID;constraint:OnDelete:RESTRICT"`
	Name            string             `gorm:"type:text;not null;uniqueIndex:uidx_servers_name,expression:lower(name)"`
	Description     string             `gorm:"type:text;not null;default:''"`
	SparkID         string             `gorm:"type:text;not null;index"`
	Spark           Spark              `gorm:"foreignKey:SparkID;constraint:OnDelete:RESTRICT"`
	EmberID         string             `gorm:"type:text;not null;index"`
	Ember           Ember              `gorm:"foreignKey:EmberID;constraint:OnDelete:RESTRICT"`
	EmberHash       string             `gorm:"type:text;not null;default:''"`
	Image           string             `gorm:"type:text;not null"`
	StartupCommand  string             `gorm:"type:text;not null;default:''"`
	StartupOverride string             `gorm:"type:text;not null;default:''"`
	GameIntegration bool               `gorm:"not null;default:false"`
	Variables       map[string]string  `gorm:"serializer:json;type:text;not null"`
	CPULimit        float64            `gorm:"not null"`
	MemoryMB        int64              `gorm:"not null"`
	DiskMB          int64              `gorm:"not null"`
	Ports           []model.ServerPort `gorm:"serializer:json;type:text;not null"`
	CreatedAt       string             `gorm:"type:text;not null;autoCreateTime:false"`
}

// Ember stores the current imported game definition.
type Ember struct {
	ID              string      `gorm:"type:text;primaryKey"`
	Name            string      `gorm:"type:text;not null;index"`
	Definition      model.Ember `gorm:"serializer:json;type:text;not null"`
	CreatedAt       string      `gorm:"type:text;not null;autoCreateTime:false"`
	UpdateCheckedAt int64       `gorm:"not null;default:0"`
	UpdateAvailable bool        `gorm:"not null;default:false"`
	UpdateError     string      `gorm:"type:text;not null;default:''"`
}

// AfterFind normalizes definitions at the persistence read boundary, including
// preloaded server associations. This changes only the in-memory projection.
func (e *Ember) AfterFind(_ *gorm.DB) error {
	e.Definition = e.Definition.Normalized()
	e.Definition.UpgradeStoredSavedataPaths()

	return nil
}

// SparkIdentity records the currently authorized client certificate.
type SparkIdentity struct {
	SparkID                 string `gorm:"type:text;primaryKey"`
	Spark                   Spark  `gorm:"foreignKey:SparkID;constraint:OnDelete:CASCADE"`
	CertificateHash         string `gorm:"type:text;not null"`
	PreviousCertificateHash string `gorm:"type:text;not null;default:''"`
	PreviousExpiresAt       int64  `gorm:"not null;default:0"`
	Certificate             []byte
}
