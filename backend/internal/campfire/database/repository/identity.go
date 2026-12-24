package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/limits"

	"gorm.io/gorm"
)

func identityUsers(tx *gorm.DB, provider string) *gorm.DB {
	return tx.Model(&database.UserIdentity{}).Select("user_id").Where("provider = ?", provider)
}

// LinkedProviders reads only the requested namespaces, never subjects or profile data.
func (r *AuthRepository) LinkedProviders(ctx context.Context, userID int64, providers ...string) (map[string]bool, error) {
	if userID == 0 || len(providers) == 0 {
		return nil, nil
	}

	var ids []string
	if err := r.db.WithContext(ctx).Model(&database.UserIdentity{}).Where("user_id = ? AND provider IN ?", userID, providers).Pluck("provider", &ids).Error; err != nil {
		return nil, err
	}

	linked := make(map[string]bool, len(ids))
	for _, id := range ids {
		linked[id] = true
	}

	return linked, nil
}

// HasProviderAdmin checks for an enabled administrator linked to this provider.
func (r *AuthRepository) HasProviderAdmin(ctx context.Context, provider string) (bool, error) {
	var count int64

	err := r.db.WithContext(ctx).Model(&database.User{}).
		Where("role_id = ? AND disabled = ? AND id IN (?)", database.AdminRole, false, identityUsers(r.db, provider)).
		Count(&count).Error

	return count > 0, err
}

// PruneLoginProviders reconciles both browser and push credentials with the
// complete startup registry. The empty provider is reserved for local logins.
func (r *AuthRepository) PruneLoginProviders(ctx context.Context, active []string, disableLocal bool) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if disableLocal {
			if err := revokeLocalIfOIDCReady(tx); err != nil {
				return err
			}
		}

		if len(active) == 0 {
			return revokeSessionBindings(tx, "provider <> ''")
		}

		return revokeSessionBindings(tx, "provider <> '' AND provider NOT IN ?", active)
	})
}

func revokeLocalIfOIDCReady(tx *gorm.DB) error {
	ready, err := NewAuthRepository(tx).HasProviderAdmin(tx.Statement.Context, database.OIDCProvider)
	if err != nil || !ready {
		return err
	}

	return revokeSessionBindings(tx, "provider = ''")
}

// IdentityInput carries verified claims and any link authorized by the browser.
// It cannot choose an account policy or a provider namespace.
type IdentityInput struct {
	Subject, Username             string
	Name, Email, Picture          string
	EmailVerified                 bool
	LinkUserID, CredentialVersion int64
	LinkSessionHash               string
}

// LoginAuthority binds a provider namespace to host policy. The zero value
// authorizes nothing; claims and session fields cannot select a provider.
type LoginAuthority struct {
	provider   string
	revalidate func(*gorm.DB) error
	accounts   func(IdentityInput) accountPolicy
}

// ProviderID returns the bound identity and session namespace, or "" for an invalid authority.
func (a LoginAuthority) ProviderID() string { return a.provider }

// Without these capabilities an external identity can only be linked by a
// recently authenticated browser and cannot modify the local account.
type accountPolicy struct {
	unlinked     func(*gorm.DB) (database.User, error)
	syncProfile  func(*gorm.DB, *database.User) error
	disableLocal func(*gorm.DB) error
}

func authorizeIdentityLink(tx *gorm.DB, input IdentityInput, session *database.UserSession, now time.Time) error {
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

// CreateIdentitySession commits identity ownership, profile changes and browser
// rotation together. Recheck approval and freshness under the logout/reset lock.
func (r *AuthRepository) CreateIdentitySession(ctx context.Context, authority LoginAuthority, input IdentityInput, session database.UserSession, clock func() time.Time) (database.UserSession, error) {
	if authority.provider == "" || session.Hash == "" || session.Hash == input.LinkSessionHash {
		return database.UserSession{}, ErrAuthentication
	}

	if input.Subject == "" || len(input.Subject) > 255 || strings.ContainsRune(input.Subject, 0) {
		return database.UserSession{}, ErrAuthentication
	}

	// Native OIDC subjects are opaque, even when they contain only whitespace.
	if authority.provider != database.OIDCProvider && strings.TrimSpace(input.Subject) == "" {
		return database.UserSession{}, ErrAuthentication
	}

	linking := input.LinkUserID != 0
	if linking != (input.LinkSessionHash != "") || !linking && input.CredentialVersion != 0 {
		return database.UserSession{}, ErrAuthentication
	}

	var policy accountPolicy
	if authority.accounts != nil {
		policy = authority.accounts(input)
	}

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if authority.revalidate != nil {
			if err := authority.revalidate(tx); err != nil {
				return err
			}
		}

		now := clock()
		if linking {
			if err := authorizeIdentityLink(tx, input, &session, now); err != nil {
				return err
			}
		}

		user, err := identityAccount(tx, authority.provider, input, policy, now)
		if err != nil {
			return err
		}

		if policy.syncProfile != nil {
			if err := policy.syncProfile(tx, &user); err != nil {
				return err
			}
		}

		session.UserID, session.CredentialVersion, session.Provider = user.ID, user.CredentialVersion, authority.provider
		if err := insertSession(tx, &session, input.LinkSessionHash, now); err != nil {
			return err
		}

		if policy.disableLocal != nil {
			if err := policy.disableLocal(tx); err != nil {
				return err
			}
		}

		session.User = user

		return tx.Preload("Permissions").Take(&session.User.Role, user.RoleID).Error
	})
	if authority.accounts == nil && errors.Is(err, gorm.ErrRecordNotFound) {
		return database.UserSession{}, ErrAuthentication
	}

	if err != nil {
		return database.UserSession{}, accessError(err)
	}

	return session, nil
}

func identityAccount(tx *gorm.DB, provider string, input IdentityInput, policy accountPolicy, now time.Time) (database.User, error) {
	var identity database.UserIdentity

	err := tx.Take(&identity, "provider = ? AND subject = ?", provider, input.Subject).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return database.User{}, err
	}

	userID := identity.UserID
	if input.LinkUserID != 0 {
		if userID != 0 && userID != input.LinkUserID {
			return database.User{}, ErrAccessConflict
		}

		userID = input.LinkUserID
	}

	var user database.User
	if userID != 0 {
		err = tx.Take(&user, userID).Error
	} else if policy.unlinked != nil {
		user, err = policy.unlinked(tx)
	} else {
		return database.User{}, ErrAuthentication
	}

	if err != nil {
		return database.User{}, err
	}

	if user.Disabled || input.LinkUserID != 0 && user.CredentialVersion != input.CredentialVersion {
		return database.User{}, ErrAuthentication
	}

	// An exact link is idempotent. Never replace a different subject: the
	// provider/user and provider/subject unique indexes arbitrate conflicts.
	if identity.UserID == 0 {
		identity = database.UserIdentity{Provider: provider, Subject: input.Subject, UserID: user.ID, CreatedAt: now.Unix()}
		if err := tx.Omit("User").Create(&identity).Error; err != nil {
			return database.User{}, err
		}
	}

	return user, nil
}
