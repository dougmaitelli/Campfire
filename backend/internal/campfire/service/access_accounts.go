package service

import (
	"context"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/utils"
)

// Users lists accounts for administrators.
func (s *AccessService) Users(ctx context.Context) ([]database.User, error) {
	return s.store.Users(ctx)
}

// Authentication middleware binds the actor to every API mutation. Internal
// provisioning and API tokens have no browser sign-in deadline.
func (s *AccessService) requireRecentActor(ctx context.Context) error {
	actor, _ := ctx.Value(actorKey{}).(Principal)
	return s.auth.requireRecentAuth(actor.recentAuthUntil)
}

// CreateUser validates and provisions a local or OIDC account.
func (s *AccessService) CreateUser(ctx context.Context, input CreateUserInput) (database.User, error) {
	if err := s.requireRecentActor(ctx); err != nil {
		return database.User{}, err
	}

	input.Name = strings.TrimSpace(input.Name)

	input.Email = utils.NormalizeEmail(input.Email)
	if !validEmail(input.Email) {
		return database.User{}, repository.ErrEmailRequired
	}

	if !validDisplayName(input.Name) {
		return database.User{}, repository.ErrAccessInput
	}

	input.Username = strings.ToLower(strings.TrimSpace(input.Username))

	var encoded string

	if input.Password == "" && s.auth.autoLinkEmail {
		if !utils.IsValidUsername(input.Username) {
			return database.User{}, ErrAuthInput
		}
	} else {
		if !validAccountInput(input.Username, input.Password) {
			return database.User{}, ErrAuthInput
		}

		release, err := s.auth.passwordWork(ctx)
		if err != nil {
			return database.User{}, err
		}
		defer release()

		encoded, err = passwordHash(input.Password)
		if err != nil {
			return database.User{}, err
		}
	}

	user := database.User{Username: input.Username, Name: input.Name, Email: input.Email, OIDCLinkEmail: &input.Email, PasswordHash: encoded, CredentialVersion: 1, RoleID: input.RoleID, Disabled: input.Disabled}
	if err := s.store.CreateUser(ctx, &user); err != nil {
		return database.User{}, err
	}

	return s.store.User(ctx, user.ID)
}

// CreateUserInput contains the account details supplied by an administrator.
type CreateUserInput struct {
	Username, Password string
	RoleID             int64
	Disabled           bool
	Name, Email        string
}

// UpdateUser changes account privileges and revokes that user's sessions.
func (s *AccessService) UpdateUser(ctx context.Context, id int64, roleID *int64, disabled *bool, password string, name, email *string) (database.User, error) {
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if !validDisplayName(trimmed) {
			return database.User{}, repository.ErrAccessInput
		}

		name = &trimmed
	}

	if email != nil {
		trimmed := utils.NormalizeEmail(*email)
		if !validEmail(trimmed) {
			return database.User{}, repository.ErrEmailRequired
		}

		email = &trimmed
	}

	recentErr := s.requireRecentActor(ctx)
	update := repository.UserUpdate{RoleID: roleID, Disabled: disabled, Name: name, Email: email, StaleSession: recentErr != nil}

	if password != "" {
		if recentErr != nil {
			return database.User{}, recentErr
		}

		if !validAccountInput("admin", password) {
			return database.User{}, ErrAuthInput
		}

		release, err := s.auth.passwordWork(ctx)
		if err != nil {
			return database.User{}, err
		}
		defer release()

		update.PasswordHash, err = passwordHash(password)
		if err != nil {
			return database.User{}, err
		}
	}

	if err := s.store.UpdateUser(ctx, id, update); err != nil {
		return database.User{}, err
	}

	return s.store.User(ctx, id)
}

func validDisplayName(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= limits.DisplayNameMax && !strings.ContainsFunc(name, unicode.IsControl)
}

func validEmail(email string) bool {
	if len(email) > limits.EmailMax || !utf8.ValidString(email) || strings.ContainsFunc(email, unicode.IsControl) {
		return false
	}

	address, err := mail.ParseAddress(email)

	return err == nil && address.Address == email && address.Name == ""
}

// DeleteUser cannot remove accounts that still own servers or the last active administrator.
func (s *AccessService) DeleteUser(ctx context.Context, id int64) error {
	return s.store.DeleteUser(ctx, id)
}
