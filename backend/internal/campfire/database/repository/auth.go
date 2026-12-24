package repository

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/buildinfo"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/sparkrelease"

	"gorm.io/gorm"
)

// Authentication errors deliberately reveal no credential details.
var (
	ErrAuthentication               = errors.New("authentication required")
	ErrRecentAuthenticationRequired = errors.New("recent authentication required")
	ErrAdminExists                  = errors.New("administrator already configured")
)

// AuthRepository serializes setup, session validation and password replacement.
type AuthRepository struct{ db *gorm.DB }

// NewAuthRepository constructs persistent administrator storage.
func NewAuthRepository(db *gorm.DB) *AuthRepository { return &AuthRepository{db: db} }

// Credential returns the first account, or nil before initial setup.
func (r *AuthRepository) Credential(ctx context.Context) (*database.User, error) {
	var admin database.User
	if err := r.db.WithContext(ctx).Order("id").First(&admin).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}

		return nil, err
	}

	return &admin, nil
}

// FindCredential looks up one normalized username without exposing lookup failures.
func (r *AuthRepository) FindCredential(ctx context.Context, username string) (*database.User, error) {
	var user database.User
	if err := r.db.WithContext(ctx).Where("lower(username) = lower(?)", username).Take(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}

		return nil, err
	}

	return &user, nil
}

// Access constructs account and permission storage on the same database.
func (r *AuthRepository) Access() *AccessRepository { return NewAccessRepository(r.db) }

// Setup atomically creates exactly one administrator and their initial session.
func (r *AuthRepository) Setup(ctx context.Context, admin database.User, session database.UserSession) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&database.User{}).Count(&count).Error; err != nil {
			return err
		}

		if count != 0 {
			return ErrAdminExists
		}

		admin.RoleID = database.AdminRole
		if err := tx.Omit("Role").Create(&admin).Error; err != nil {
			return err
		}

		// Initial setup is not an upgrade. Older installations have no watermark.
		if err := tx.Create(&database.PanelRelease{ID: 1, Version: buildinfo.Version}).Error; err != nil {
			return err
		}

		session.UserID = admin.ID

		return tx.Omit("User").Create(&session).Error
	})
}

// ChangelogLease limits how long an abandoned tab can block another viewer.
const ChangelogLease = 2 * time.Minute

func firstActiveAdmin(db *gorm.DB) *gorm.DB {
	return db.Model(&database.User{}).Select("id").Where("role_id = ? AND disabled = ?", database.AdminRole, false).Order("id").Limit(1)
}

// ReserveChangelog serializes display across tabs, devices and panel processes.
// Only the original tab can renew its reservation or acknowledge that version.
func (r *AuthRepository) ReserveChangelog(ctx context.Context, userID int64, version, tab string, now time.Time) (bool, error) {
	var reserved bool

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var admin database.User
		if err := firstActiveAdmin(tx).Find(&admin).Error; err != nil {
			return err
		}

		if admin.ID != userID {
			return nil
		}

		release := database.PanelRelease{ID: 1}
		if err := tx.FirstOrCreate(&release).Error; err != nil {
			return err
		}

		// A custom build label cannot establish release ordering.
		if sparkrelease.ValidVersion(release.Version) && !sparkrelease.UpdateAvailable(release.Version, version) {
			return nil
		}

		// A new release or a change of administrator supersedes an old reservation.
		prefix := changelogViewerPrefix(userID, version)
		if release.LeaseUntil > now.Unix() && strings.HasPrefix(release.Viewer, prefix) && release.Viewer != prefix+tab {
			return nil
		}

		reserved = true

		return tx.Model(&release).Updates(map[string]any{"viewer": prefix + tab, "lease_until": now.Add(ChangelogLease).Unix()}).Error
	})

	return reserved && err == nil, err
}

func changelogViewerPrefix(userID int64, version string) string {
	return strconv.FormatInt(userID, 10) + ":" + version + ":"
}

// AcknowledgeChangelog is idempotent. A delayed dismissal cannot acknowledge
// another tab's reservation or overwrite a newer version.
func (r *AuthRepository) AcknowledgeChangelog(ctx context.Context, userID int64, version, tab string) error {
	db := r.db.WithContext(ctx)

	return db.Model(&database.PanelRelease{}).
		Where("id = 1 AND viewer = ? AND (?) = ?", changelogViewerPrefix(userID, version)+tab, firstActiveAdmin(db), userID).
		Updates(map[string]any{"version": version, "viewer": "", "lease_until": 0}).Error
}

// CreateSession is for password logins. External sessions require the authority
// and identity checks in CreateIdentitySession.
func (r *AuthRepository) CreateSession(ctx context.Context, session database.UserSession, previous string, now time.Time, proof ...MFAProof) error {
	if session.Provider != "" {
		return ErrAuthentication
	}

	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var admin database.User
		if err := tx.Take(&admin, session.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAuthentication
			}

			return err
		}

		if admin.Disabled || admin.CredentialVersion != session.CredentialVersion {
			return ErrAuthentication
		}

		factor, err := readMFA(tx, session.UserID)
		if err != nil {
			return err
		}

		var supplied MFAProof
		if len(proof) > 0 {
			supplied = proof[0]
		}

		if err := consumeMFA(tx, &factor, supplied); err != nil {
			return err
		}

		return insertSession(tx, &session, previous, now)
	})
}

// insertSession rotates browser and push bindings in the caller's login transaction.
func insertSession(tx *gorm.DB, session *database.UserSession, previous string, now time.Time) error {
	// A login can replace an expired cookie whose row was already pruned.
	// Never carry a different account's subscriptions across that switch.
	if err := tx.Where("hash = ? AND user_id <> ?", previous, session.UserID).Delete(&database.PushSubscription{}).Error; err != nil {
		return err
	}

	if err := tx.Model(&database.PushSubscription{}).Where("hash = ? AND user_id = ? AND credential_version = ?", previous, session.UserID, session.CredentialVersion).Updates(map[string]any{"hash": session.Hash, "provider": session.Provider}).Error; err != nil {
		return err
	}

	if err := tx.Where("hash = ?", previous).Or(tx.Not(liveSession(now))).Delete(&database.UserSession{}).Error; err != nil {
		return err
	}

	var oldest []string
	if err := tx.Model(&database.UserSession{}).Where("user_id = ?", session.UserID).Order("last_seen_at DESC, hash").Offset(limits.MaxSessionsPerUser-1).Pluck("hash", &oldest).Error; err != nil {
		return err
	}

	if len(oldest) != 0 {
		if err := revokeSessionBindings(tx, "hash IN ?", oldest); err != nil {
			return err
		}
	}

	return tx.Omit("User").Create(session).Error
}

// Session verifies expiry and credential generation before refreshing activity.
func (r *AuthRepository) Session(ctx context.Context, hash string, now time.Time) (database.UserSession, string, error) {
	var session database.UserSession

	var username string

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := tx.Where("hash = ?", hash).Where(liveSession(now)).Take(&session).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAuthentication
			}

			return err
		}

		var admin database.User
		if err := tx.Preload("Role.Permissions").Take(&admin, session.UserID).Error; err != nil {
			return err
		}

		if admin.Disabled || admin.CredentialVersion != session.CredentialVersion {
			return ErrAuthentication
		}

		username = admin.Username
		session.User = admin

		if now.Unix()-session.LastSeenAt >= int64(limits.SessionTouchInterval.Seconds()) {
			return tx.Model(&session).Omit("User").Update("last_seen_at", now.Unix()).Error
		}

		return nil
	})

	return session, username, err
}

// Revoke removes a session immediately; unknown identities are harmless.
func (r *AuthRepository) Revoke(ctx context.Context, hash string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return revokeSessionBindings(tx, "hash = ?", hash)
	})
}

// ResetPassword recovers the first administrator and revokes that account's sessions.
func (r *AuthRepository) ResetPassword(ctx context.Context, encoded string) error {
	return r.ResetPasswordFor(ctx, "", encoded)
}

// ResetPasswordFor recovers one administrator without revoking other accounts' sessions.
func (r *AuthRepository) ResetPasswordFor(ctx context.Context, username, encoded string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var admin database.User

		query := tx.Where("role_id = ?", database.AdminRole)
		if username != "" {
			query = query.Where("lower(username) = lower(?)", username)
		}

		if err := query.Order("id").First(&admin).Error; err != nil {
			return ErrAuthentication
		}

		result := tx.Model(&database.User{}).Where("id = ?", admin.ID).Updates(map[string]any{"password_hash": encoded, "disabled": false, "credential_version": gorm.Expr("credential_version + 1")})
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected != 1 {
			return ErrAuthentication
		}

		return revokeSessionBindings(tx, "user_id = ?", admin.ID)
	})
}
