package repository

import (
	"errors"

	"gorm.io/gorm"
)

// Account and access errors distinguish invalid requests from permission failures.
var (
	ErrAccessDenied   = errors.New("you do not have permission for this action")
	ErrEmailRequired  = errors.New("a valid email address is required")
	ErrAccessInput    = errors.New("invalid account, role or server assignment")
	ErrAccessConflict = errors.New("account or role is already in use")
	ErrLastAdmin      = errors.New("at least one enabled administrator is required")
	ErrAccessNotFound = errors.New("account or role not found")
)

// AccessRepository persists account roles, ownership, memberships and provisioning grants.
type AccessRepository struct {
	db            *gorm.DB
	oidcEnabled   bool
	requireOIDC   bool
	autoLinkEmail bool
}

// NewAccessRepository constructs access storage on the panel database.
func NewAccessRepository(db *gorm.DB) *AccessRepository { return &AccessRepository{db: db} }

// WithOIDCPolicy applies native account provisioning and administrator recovery rules.
func (r *AccessRepository) WithOIDCPolicy(enabled, requireOIDC, autoLinkEmail bool) *AccessRepository {
	r.oidcEnabled, r.requireOIDC, r.autoLinkEmail = enabled, requireOIDC, autoLinkEmail
	return r
}

func accessError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrAccessNotFound
	}

	if errors.Is(err, gorm.ErrDuplicatedKey) || errors.Is(err, gorm.ErrForeignKeyViolated) {
		return ErrAccessConflict
	}

	return err
}
