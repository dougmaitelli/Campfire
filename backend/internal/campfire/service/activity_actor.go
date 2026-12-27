package service

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

type actorKey struct{}

// WithActor binds authenticated identity to service mutations and their execution records.
func WithActor(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, actorKey{}, principal)
}

func (s *ActivityService) principal(ctx context.Context, userID int64) (Principal, error) {
	user, err := s.auth.store.Access().User(ctx, userID)
	if err != nil {
		return Principal{}, err
	}

	if user.Disabled {
		return Principal{}, repository.ErrAccessDenied
	}

	role, err := s.auth.store.Access().Role(ctx, user.RoleID)
	if err != nil {
		return Principal{}, err
	}

	user.Role = role

	return PrincipalFromSession(database.UserSession{UserID: user.ID, User: user}), nil
}

func (s *ActivityService) authorize(ctx context.Context, principal Principal, serverID string, required model.PermissionID) error {
	permissions, err := s.auth.Access().ServerPermissions(ctx, principal, serverID)
	if err != nil {
		return err
	}

	if !slices.Contains(permissions, accessperm.ServerView) {
		return ErrServerNotFound
	}

	if required == "" || !slices.Contains(permissions, required) {
		return repository.ErrAccessDenied
	}

	return nil
}

// BeginManual records a directly requested mutation before dispatch while preserving the API contract.
func (s *ActivityService) BeginManual(ctx context.Context, serverID string, action model.ServerAction, content string) (database.ScheduleRun, error) {
	principal, ok := ctx.Value(actorKey{}).(Principal)
	if !ok {
		return database.ScheduleRun{}, errors.New("execution requires an authenticated actor")
	}

	server, err := s.lifecycle.Servers.Get(ctx, serverID)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	run := database.ScheduleRun{ID: rand.Text(), ServerID: serverID, ServerName: server.Name, UserID: principal.UserID, Username: principal.Username, Action: action, Content: content, State: execution.Dispatching, CreatedAt: time.Now().Unix(), StartedAt: time.Now().Unix()}
	run.AuthorizationScopes = principal.TokenScopes

	if action == model.ServerActionBackup {
		run.BackupMode = model.BackupMode(content).Normalized()
	}

	return run, s.Store.CreateRun(ctx, &run)
}
