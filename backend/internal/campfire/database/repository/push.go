package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"campfire/internal/campfire/database"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/webpush"
	"campfire/internal/shared/limits"

	"gorm.io/gorm"
)

// Registration errors distinguish a stale login from a device belonging to another user.
var (
	ErrPushSession          = errors.New("no active matching browser session")
	ErrPushEndpointConflict = errors.New("push endpoint already registered to another account")
)

const (
	pushLifetime = 24 * time.Hour
	pushLease    = time.Minute
	pushAttempts = 8
)

// PushRepository persists installed devices and their pending inbox deliveries.
type PushRepository struct{ db *gorm.DB }

// NewPushRepository uses the panel database that owns notifications and sessions.
func NewPushRepository(db *gorm.DB) *PushRepository { return &PushRepository{db: db} }

func endpointDigest(endpoint string) string {
	digest := sha256.Sum256([]byte(endpoint))
	return hex.EncodeToString(digest[:])
}

// Never touch last_seen_at: background deliveries must not keep a login alive.
const activePushLogin = `users.disabled = false AND users.deleted_at IS NULL
 AND users.credential_version = user_sessions.credential_version
 AND user_sessions.expires_at > ? AND user_sessions.last_seen_at > ?`

func pushLogin(tx *gorm.DB, userID int64, hash string) (database.UserSession, error) {
	now := time.Now()

	var login database.UserSession

	err := tx.Select("user_sessions.provider, user_sessions.credential_version").Joins("JOIN users ON users.id = user_sessions.user_id").
		Where(activePushLogin, now.Unix(), now.Add(-limits.SessionIdleTimeout).Unix()).
		Where("user_sessions.user_id = ? AND user_sessions.hash = ?", userID, hash).Take(&login).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return login, ErrPushSession
	}

	return login, err
}

// Upsert binds a validated device to its owner without replaying old inbox items.
func (r *PushRepository) Upsert(ctx context.Context, userID int64, hash string, sub webpush.Subscription) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		login, err := pushLogin(tx, userID, hash)
		if err != nil {
			return err
		}

		digest := endpointDigest(sub.Endpoint)

		var old database.PushSubscription

		err = tx.Where("endpoint_digest = ?", digest).Take(&old).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
		case err != nil:
			return err
		case old.UserID != userID:
			return ErrPushEndpointConflict
		case old.CredentialVersion == login.CredentialVersion && old.P256dh == sub.Keys.P256dh && old.Auth == sub.Keys.Auth:
			if old.SessionHash == hash {
				return nil
			}

			return tx.Model(&old).Updates(map[string]any{"hash": hash, "provider": login.Provider}).Error
		default:
			if err := tx.Delete(&old).Error; err != nil {
				return err
			}
		}

		return tx.Create(&database.PushSubscription{UserID: userID, CredentialVersion: login.CredentialVersion, Provider: login.Provider, SessionHash: hash, EndpointDigest: digest, Endpoint: sub.Endpoint, P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth}).Error
	})
}

// Disable discards only the specified registration bound to the current login.
func (r *PushRepository) Disable(ctx context.Context, userID int64, hash, endpoint string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if _, err := pushLogin(tx, userID, hash); err != nil {
			return err
		}

		return tx.Where("user_id = ? AND hash = ? AND endpoint_digest = ?", userID, hash, endpointDigest(endpoint)).Delete(&database.PushSubscription{}).Error
	})
}

func enqueuePush(tx *gorm.DB, notificationID int64, now time.Time) error {
	return tx.Exec(`INSERT INTO push_jobs (notification_id, subscription_id, next_attempt_at, expires_at)
 SELECT nr.notification_id, ps.id, ?, ? FROM notification_recipients nr
 JOIN push_subscriptions ps ON ps.user_id = nr.user_id
 JOIN users ON users.id = nr.user_id AND users.credential_version = ps.credential_version
 WHERE nr.notification_id = ? AND users.disabled = false AND users.deleted_at IS NULL`,
		now.Unix(), now.Add(pushLifetime).Unix(), notificationID).Error
}

// PushDelivery is a leased send attempt; Finish must present the same lease.
type PushDelivery struct {
	ID             int64
	NotificationID int64
	Subscription   webpush.Subscription
	Attempts       int
	ExpiresAt      time.Time
	Lease          string
}

// Claim reserves one attempt. Invalid work is discarded, not retried after
// access is restored. All checks use the actual session owner, never a preview identity.
func (r *PushRepository) Claim(ctx context.Context, now time.Time) (*PushDelivery, error) {
	for {
		var (
			result    *PushDelivery
			discarded bool
		)

		err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
			var job database.PushJob

			err := tx.Preload("Subscription").Where("next_attempt_at <= ?", now.Unix()).Order("next_attempt_at, id").Take(&job).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}

			if err != nil {
				return err
			}

			discarded = true
			sub := job.Subscription

			var owner struct {
				UserID    int64
				RoleID    int64
				SparkView bool
			}

			err = tx.Model(&database.User{}).Select("users.id AS user_id, users.role_id, EXISTS (SELECT 1 FROM role_permissions WHERE role_id = users.role_id AND permission = ?) AS spark_view", accessperm.SparksManage).Where("users.id = ? AND users.credential_version = ? AND users.disabled = false", sub.UserID, sub.CredentialVersion).Take(&owner).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return tx.Delete(&sub).Error
			}

			if err != nil {
				return err
			}

			if job.ExpiresAt <= now.Unix() || job.Attempts >= pushAttempts {
				return tx.Delete(&job).Error
			}

			admin := owner.RoleID == database.AdminRole

			var count int64
			if err := notificationVisible(tx, NotificationAccess{UserID: owner.UserID, Admin: admin, ServerView: true, SparkView: admin || owner.SparkView}).Where("notifications.id = ?", job.NotificationID).Count(&count).Error; err != nil {
				return err
			}

			if count == 0 {
				return tx.Delete(&job).Error
			}

			discarded = false
			result = &PushDelivery{ID: job.ID, NotificationID: job.NotificationID, Subscription: webpush.Subscription{Endpoint: sub.Endpoint, Keys: webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth}}, Attempts: job.Attempts + 1, ExpiresAt: time.Unix(job.ExpiresAt, 0), Lease: rand.Text()}

			return tx.Model(&job).Updates(map[string]any{"lease": result.Lease, "attempts": result.Attempts, "next_attempt_at": now.Add(pushLease).Unix()}).Error
		})
		if err != nil {
			return nil, err
		}

		if !discarded {
			return result, nil
		}
	}
}

// Finish ignores stale responses after rotation, revocation or lease takeover.
func (r *PushRepository) Finish(ctx context.Context, d *PushDelivery, retryAt time.Time, invalidSubscription bool) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		job := tx.Model(&database.PushJob{}).Where("id = ? AND lease = ?", d.ID, d.Lease)
		if invalidSubscription {
			return tx.Where("id IN (?)", job.Select("subscription_id")).Delete(&database.PushSubscription{}).Error
		}

		if retryAt.IsZero() || !retryAt.Before(d.ExpiresAt) || d.Attempts >= pushAttempts {
			return job.Delete(&database.PushJob{}).Error
		}

		return job.Updates(map[string]any{"next_attempt_at": retryAt.Unix(), "lease": ""}).Error
	})
}
