package service

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/recurrence"
	"campfire/internal/shared/model"
)

// Save validates a recurrence and assigns its execution identity to the editing user.
func (s *ActivityService) Save(ctx context.Context, principal Principal, item database.Schedule, create bool) (database.Schedule, error) {
	if err := s.authorize(ctx, principal, item.ServerID, accessperm.ServerSchedulesManage); err != nil {
		return database.Schedule{}, err
	}

	plugin := item.Action == database.ScheduleActionPlugin
	if plugin && !principal.CanManagePlugins() {
		return database.Schedule{}, repository.ErrAccessDenied
	}

	if item.InitialBackup && (!create || item.Action != model.ServerActionBackup) {
		return database.Schedule{}, repository.ErrAccessInput
	}

	if create {
		item.ID = rand.Text()
		if item.InitialBackup {
			item.InitialServerID = &item.ServerID
		}
	} else {
		old, err := s.Store.Schedule(ctx, item.ID)
		if err != nil {
			return database.Schedule{}, err
		}

		wasPlugin := old.Action == database.ScheduleActionPlugin
		if wasPlugin && !principal.CanManagePlugins() {
			return database.Schedule{}, repository.ErrAccessDenied
		}

		if old.ServerID != item.ServerID || wasPlugin != plugin {
			return database.Schedule{}, repository.ErrAccessInput
		}

		if item.Revision != 0 && item.Revision != old.Revision {
			return database.Schedule{}, repository.ErrScheduleChanged
		}

		item.Revision, item.CreatedAt = old.Revision, old.CreatedAt
		if item.Action == model.ServerActionCommand && old.Action == model.ServerActionCommand && item.Command == "" {
			item.Command = old.Command
		}
	}

	item.Name = strings.TrimSpace(item.Name)
	if item.Name == "" || utf8.RuneCountInString(item.Name) > 100 || strings.ContainsFunc(item.Name, unicode.IsControl) {
		return database.Schedule{}, repository.ErrAccessInput
	}

	item.CronExpression = strings.Join(strings.Fields(item.CronExpression), " ")

	item.TimeZone = strings.TrimSpace(item.TimeZone)
	if item.TimeZone == "" {
		item.TimeZone = "UTC"
	}

	if item.CronExpression == "" {
		if item.NextRunAt <= 0 || item.Enabled && item.NextRunAt <= time.Now().Unix() {
			return database.Schedule{}, repository.ErrAccessInput
		}
	} else {
		next, err := recurrence.Next(item.CronExpression, item.TimeZone, time.Now(), 1)
		if err != nil {
			return database.Schedule{}, repository.ErrAccessInput
		}

		item.NextRunAt = next[0]
	}

	if plugin {
		if item.PluginID == "" || item.PluginAction == "" || item.PluginDigest == "" || item.OnlyWhenRunning ||
			item.Command != "" || item.BackupMode != "" || item.BackupStopServer || item.InitialServerID != nil {
			return database.Schedule{}, repository.ErrAccessInput
		}
	} else if err := s.validateSparkSchedule(ctx, principal, &item); err != nil {
		return database.Schedule{}, err
	}

	if item.Action != model.ServerActionBackup {
		item.BackupMode = model.BackupModeFull
		item.BackupStopServer = false
	}

	item.RunAsUserID, item.Username = principal.UserID, principal.Username
	item.AuthorizationScopes = principal.TokenScopes

	if err := s.Store.SaveSchedule(ctx, &item, create); err != nil {
		return database.Schedule{}, err
	}

	return item, nil
}

func (s *ActivityService) validateSparkSchedule(ctx context.Context, principal Principal, item *database.Schedule) error {
	if item.PluginID != "" || item.PluginAction != "" || item.PluginDigest != "" || item.PluginManual {
		return repository.ErrAccessInput
	}

	if !slices.Contains([]model.ServerAction{model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup, model.ServerActionCommand}, item.Action) {
		return repository.ErrAccessInput
	}

	server, err := s.lifecycle.Servers.Get(ctx, item.ServerID)
	if err != nil {
		return err
	}

	if item.Action == model.ServerActionCommand {
		if !server.ConsoleCommands {
			return errConsoleCommandsUnsupported
		}

		if strings.TrimSpace(item.Command) == "" || len(item.Command) > 4096 || strings.ContainsAny(item.Command, "\r\n\x00") {
			return repository.ErrAccessInput
		}
	} else {
		item.Command = ""
	}

	if item.Action == model.ServerActionBackup {
		item.BackupMode = item.BackupMode.Normalized()
		if _, err := s.lifecycle.backupOptions(ctx, item.ServerID, item.BackupMode); err != nil {
			return err
		}
	}

	return s.authorize(ctx, principal, item.ServerID, accessperm.Action(item.Action))
}

func (s *ActivityService) authorizedSchedule(ctx context.Context, principal Principal, id string, revision int64, required model.PermissionID) (database.Schedule, error) {
	item, err := s.Store.Schedule(ctx, id)
	if err != nil {
		return database.Schedule{}, err
	}

	if err := s.authorize(ctx, principal, item.ServerID, required); err != nil {
		return database.Schedule{}, err
	}

	if item.Action == database.ScheduleActionPlugin {
		if !principal.CanManagePlugins() {
			return database.Schedule{}, repository.ErrAccessDenied
		}
	} else if err := s.authorize(ctx, principal, item.ServerID, accessperm.Action(item.Action)); err != nil {
		return database.Schedule{}, err
	}

	// Even without a client precondition, the repository must only mutate
	// the exact definition whose action and permissions we just checked.
	if revision != 0 && item.Revision != revision {
		return database.Schedule{}, repository.ErrScheduleChanged
	}

	return item, nil
}

// SetEnabled changes a schedule's enabled state with the same authority as editing it.
func (s *ActivityService) SetEnabled(ctx context.Context, principal Principal, id string, revision int64, enabled bool) (database.Schedule, error) {
	item, err := s.authorizedSchedule(ctx, principal, id, revision, accessperm.ServerSchedulesManage)
	if err != nil {
		return database.Schedule{}, err
	}

	if enabled && item.Action == model.ServerActionCommand {
		server, err := s.lifecycle.Servers.Get(ctx, item.ServerID)
		if err != nil {
			return database.Schedule{}, err
		}

		if !server.ConsoleCommands {
			return database.Schedule{}, errConsoleCommandsUnsupported
		}
	}

	return s.Store.SetScheduleEnabled(ctx, id, enabled, repository.ScheduleActor{UserID: principal.UserID, Revision: item.Revision, Scopes: principal.TokenScopes})
}

// Remove stops future recurrences while retaining execution and audit history.
func (s *ActivityService) Remove(ctx context.Context, principal Principal, id string, revision int64) error {
	item, err := s.authorizedSchedule(ctx, principal, id, revision, accessperm.ServerSchedulesManage)
	if err != nil {
		return err
	}

	return s.Store.DeleteSchedule(ctx, id, item.Revision)
}

// RunNow uses the latest authorized definition unless a specific revision is requested.
func (s *ActivityService) RunNow(ctx context.Context, principal Principal, id string, revision int64) (database.ScheduleRun, error) {
	item, err := s.authorizedSchedule(ctx, principal, id, revision, accessperm.ServerSchedulesRun)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	if item.Action == database.ScheduleActionPlugin && !item.PluginManual {
		return database.ScheduleRun{}, repository.ErrAccessDenied
	}

	run, err := s.Store.ClaimSchedule(ctx, id, time.Now(), &repository.ScheduleActor{UserID: principal.UserID, Revision: item.Revision, Scopes: principal.TokenScopes})
	if err != nil {
		return database.ScheduleRun{}, err
	}

	if run.Action == database.ScheduleActionPlugin {
		return run, nil
	}

	if err := s.process(ctx, run); err != nil {
		return database.ScheduleRun{}, err
	}

	return s.Store.Run(ctx, run.ID)
}
