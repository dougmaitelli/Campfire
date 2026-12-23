package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/utils"
	"campfire/internal/shared/validation"

	"gorm.io/gorm"
)

const oidcUsernameSuffixLength = 12

func authorizeOIDCLink(tx *gorm.DB, input OIDCAccountInput, session *database.UserSession, now time.Time) error {
	var login database.UserSession
	if err := tx.Where(liveSession(now)).Take(&login, "hash = ? AND user_id = ? AND credential_version = ?", input.LinkSessionHash, input.LinkUserID, input.CredentialVersion).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAuthentication
		}

		return err
	}

	if login.StaySignedIn && login.CreatedAt <= now.Add(-limits.RecentAuthenticationWindow).Unix() {
		return ErrRecentAuthenticationRequired
	}

	// Linking changes the login provider, not the authorization deadline.
	session.CreatedAt, session.ExpiresAt, session.StaySignedIn = login.CreatedAt, login.ExpiresAt, login.StaySignedIn

	return nil
}

// CreateOIDCSession commits the identity, profile and browser rotation together.
// Check freshness after acquiring the same write lock used by logout and resets.
func (r *AuthRepository) CreateOIDCSession(ctx context.Context, input OIDCAccountInput, session database.UserSession, clock func() time.Time) (database.UserSession, error) {
	input.Email = utils.NormalizeEmail(input.Email)

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		now := clock()
		if input.LinkUserID != 0 {
			if err := authorizeOIDCLink(tx, input, &session, now); err != nil {
				return err
			}
		}

		var user database.User

		var identity database.UserIdentity

		err := tx.Take(&identity, "provider = ? AND subject = ?", database.OIDCProvider, input.Subject).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		if err == nil {
			if input.LinkUserID != 0 && identity.UserID != input.LinkUserID {
				return ErrAccessConflict
			}

			if err := tx.Take(&user, identity.UserID).Error; err != nil {
				return err
			}
		} else {
			if input.LinkUserID != 0 {
				if err := tx.Take(&user, input.LinkUserID).Error; err != nil {
					return err
				}

				linked, err := NewAuthRepository(tx).HasIdentity(ctx, user.ID, database.OIDCProvider)
				if err != nil {
					return err
				}

				if linked {
					return ErrAccessConflict
				}
			} else if input.Options.AutoLinkEmail && input.Email != "" {
				user, err = oidcEmailAccount(tx, input.Email, input.Options.EmailVerified)
				if err != nil {
					return err
				}
			}

			if user.ID == 0 {
				if input.Email == "" {
					return ErrEmailRequired
				}

				var count int64
				if err := tx.Model(&database.User{}).Count(&count).Error; err != nil {
					return err
				}

				if count == 0 {
					return ErrAuthentication
				}

				username, err := oidcAvailableUsername(tx, input.Username)
				if err != nil {
					return err
				}

				user = database.User{Username: username, Email: input.Email, CredentialVersion: 1, RoleID: database.UserRole}
				if err := tx.Omit("Role").Create(&user).Error; err != nil {
					return err
				}
			}
		}

		if user.Disabled || input.LinkUserID != 0 && user.CredentialVersion != input.CredentialVersion {
			return ErrAuthentication
		}

		if identity.UserID == 0 {
			if err := tx.Omit("User").Create(&database.UserIdentity{Provider: database.OIDCProvider, Subject: input.Subject, UserID: user.ID, CreatedAt: now.Unix()}).Error; err != nil {
				return err
			}
		}

		user.OIDCNameManaged, user.OIDCEmailManaged = true, true
		updates := map[string]any{"oidc_name_managed": user.OIDCNameManaged, "oidc_email_managed": user.OIDCEmailManaged}

		if input.Name != "" {
			user.Name = input.Name
			updates["name"] = input.Name
		}

		if input.Email != "" {
			if user.OIDCLinkEmail != nil && *user.OIDCLinkEmail != input.Email {
				user.OIDCLinkEmail = nil
				updates["oidc_link_email"] = nil
			}

			user.Email = input.Email
			updates["email"] = input.Email
		}

		if input.Picture != "" {
			user.Picture = input.Picture
			updates["picture"] = input.Picture
		}

		if err := tx.Model(&user).Updates(updates).Error; err != nil {
			return err
		}

		session.UserID, session.CredentialVersion, session.Provider = user.ID, user.CredentialVersion, database.OIDCProvider
		if err := insertSession(tx, &session, input.LinkSessionHash, now); err != nil {
			return err
		}

		if input.Options.DisableLocal {
			ready, err := NewAuthRepository(tx).HasProviderAdmin(ctx, database.OIDCProvider)
			if err != nil {
				return err
			}

			if ready {
				if err := pruneLoginProviders(tx, database.OIDCProvider, true); err != nil {
					return err
				}
			}
		}

		session.User = user

		return tx.Preload("Permissions").Take(&session.User.Role, user.RoleID).Error
	})
	if err != nil {
		return database.UserSession{}, accessError(err)
	}

	return session, nil
}

// OIDCAccountOptions controls automatic linking and password login policy.
type OIDCAccountOptions struct {
	AutoLinkEmail bool
	EmailVerified bool
	DisableLocal  bool
}

// OIDCAccountInput binds provider claims and optional local-session authorization.
type OIDCAccountInput struct {
	Subject, Username             string
	LinkUserID, CredentialVersion int64
	LinkSessionHash               string
	Name, Email, Picture          string
	Options                       OIDCAccountOptions
}

func oidcAvailableUsername(tx *gorm.DB, preferred string) (string, error) {
	username := preferred

	for {
		var count int64
		// Deleted accounts also reserve their usernames in the unique index.
		if err := tx.Unscoped().Model(&database.User{}).Where("lower(username) = lower(?)", username).Count(&count).Error; err != nil {
			return "", err
		}

		if count == 0 {
			return username, nil
		}

		suffix := strings.ToLower(rand.Text()[:oidcUsernameSuffixLength])
		baseLength := min(len(preferred), limits.UsernameMax-len(suffix)-1)
		username = preferred[:baseLength] + "-" + suffix
	}
}

func oidcEmailAccount(tx *gorm.DB, email string, verified bool) (database.User, error) {
	var user database.User

	err := tx.Where("oidc_link_email = ?", email).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return database.User{}, nil
	}

	if err != nil {
		return database.User{}, err
	}

	if !verified || user.Disabled {
		return database.User{}, ErrAuthentication
	}

	var count int64
	if err := tx.Model(&database.UserIdentity{}).Where("user_id = ?", user.ID).Count(&count).Error; err != nil {
		return database.User{}, err
	}

	if count != 0 {
		return database.User{}, ErrAccessConflict
	}

	return user, nil
}

// An existing subject always signs in to its original account, even if an admin
// reserves the same email elsewhere. Check in the same transaction as the reservation.
func (r *AccessRepository) checkOIDCLinkEmail(tx *gorm.DB, email string) error {
	if !r.autoLinkEmail {
		return nil
	}

	// Older profiles can contain a Unicode or mixed-case domain. Narrow by the
	// case-sensitive local-part before comparing domains using the sign-in rules.
	mailboxPrefix := email[:strings.LastIndexByte(email, '@')+1]
	linked := identityUsers(tx, database.OIDCProvider)

	var candidates []struct{ Username, Email string }
	if err := tx.Model(&database.User{}).Select("username, email").
		Where("id IN (?) AND substr(trim(email), 1, length(?)) = ?", linked, mailboxPrefix, mailboxPrefix).
		Find(&candidates).Error; err != nil {
		return err
	}

	var username string

	for _, candidate := range candidates {
		if utils.NormalizeEmail(candidate.Email) == email {
			if username != "" {
				return validation.Detail(ErrAccessConflict, "access.oidc.email_ambiguous")
			}

			username = candidate.Username
		}
	}

	if username != "" {
		return validation.Detail(ErrAccessConflict, "access.oidc.email_in_use", username)
	}

	return nil
}
