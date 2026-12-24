package repository

import (
	"crypto/rand"
	"errors"
	"strings"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/utils"
	"campfire/internal/shared/validation"

	"gorm.io/gorm"
)

const oidcUsernameSuffixLength = 12

// NativeOIDCAuthority permits host-managed accounts only for the native provider.
func NativeOIDCAuthority(options OIDCAccountOptions) LoginAuthority {
	return LoginAuthority{provider: database.OIDCProvider, accounts: options.accounts}
}

// OIDCAccountOptions controls automatic linking and password login policy.
type OIDCAccountOptions struct {
	AutoLinkEmail bool
	DisableLocal  bool
}

func (options OIDCAccountOptions) accounts(input IdentityInput) accountPolicy {
	input.Email = utils.NormalizeEmail(input.Email)

	policy := accountPolicy{
		unlinked:    func(tx *gorm.DB) (database.User, error) { return options.unlinkedAccount(tx, input) },
		syncProfile: func(tx *gorm.DB, user *database.User) error { return syncOIDCProfile(tx, user, input) },
	}
	if options.DisableLocal {
		policy.disableLocal = revokeLocalIfOIDCReady
	}

	return policy
}

func (options OIDCAccountOptions) unlinkedAccount(tx *gorm.DB, input IdentityInput) (database.User, error) {
	if options.AutoLinkEmail && input.Email != "" {
		user, err := oidcEmailAccount(tx, input.Email, input.EmailVerified)
		if err != nil || user.ID != 0 {
			return user, err
		}
	}

	if input.Email == "" {
		return database.User{}, ErrEmailRequired
	}

	var count int64
	if err := tx.Model(&database.User{}).Count(&count).Error; err != nil {
		return database.User{}, err
	}

	if count == 0 {
		return database.User{}, ErrAuthentication
	}

	username, err := oidcAvailableUsername(tx, input.Username)
	if err != nil {
		return database.User{}, err
	}

	user := database.User{Username: username, Email: input.Email, CredentialVersion: 1, RoleID: database.UserRole}
	if err := tx.Omit("Role").Create(&user).Error; err != nil {
		return database.User{}, err
	}

	return user, nil
}

func syncOIDCProfile(tx *gorm.DB, user *database.User, input IdentityInput) error {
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

	return tx.Model(user).Updates(updates).Error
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
