package service

import (
	"context"
	"errors"
	"slices"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

// UnrestrictedAdmin reports whether the credential has full administrator access.
func (p Principal) UnrestrictedAdmin() bool {
	return p.Admin && p.Allows(accessperm.AllAccess)
}

// CanManageTransfers applies to creation, history and changes to a transfer.
func (p Principal) CanManageTransfers() bool {
	return p.Allows(accessperm.SparksManage) && p.Allows(accessperm.ServersManageAll)
}

// JobHistoryTypes scopes history and activity to the requested server's grants.
func (p Principal) JobHistoryTypes(grants []model.PermissionID) []model.JobType {
	types := []model.JobType{}
	if canConfigure(grants) {
		types = append(types, model.JobCopy)
	}

	if p.CanManageTransfers() {
		types = append(types, model.JobTransfer)
	}

	return types
}

func canConfigure(grants []model.PermissionID) bool {
	return slices.Contains(grants, accessperm.ServerConfigure)
}

// CanCopyFiles requires both configuration and file access on the source.
func CanCopyFiles(grants []model.PermissionID) bool {
	return canConfigure(grants) && slices.Contains(grants, accessperm.ServerFilesRead)
}

// JobActions combines current grants with the checkpoint's available actions.
type JobActions struct {
	CanRetry, CanCancel bool
}

// JobActions is for already visible history. Terminal rows need no grant lookups.
func (s *AccessService) JobActions(ctx context.Context, p Principal, job database.ServerJob) (JobActions, error) {
	if !job.CanRetry() && !job.CanCancel() {
		return JobActions{}, nil
	}

	return s.jobAccess(ctx, p, job, false)
}

// CheckJobChange checks visibility even when the checkpoint permits no actions.
// The repository still guards the transition against a concurrent worker.
func (s *AccessService) CheckJobChange(ctx context.Context, p Principal, job database.ServerJob, cancel bool) error {
	actions, err := s.jobAccess(ctx, p, job, true)
	if err != nil {
		return err
	}

	if cancel && !actions.CanCancel || !cancel && !actions.CanRetry {
		return repository.ErrAccessDenied
	}

	return nil
}

func (s *AccessService) jobAccess(ctx context.Context, p Principal, job database.ServerJob, checkVisibility bool) (JobActions, error) {
	actions := JobActions{CanRetry: job.CanRetry(), CanCancel: job.CanCancel()}
	if job.Type == model.JobTransfer {
		if !p.CanManageTransfers() {
			return JobActions{}, repository.ErrAccessNotFound
		}

		return actions, nil
	}

	if p.UnrestrictedAdmin() {
		return actions, nil
	}

	source, err := s.jobServerPermissions(ctx, p, job.SourceServerID)
	if err != nil {
		return JobActions{}, err
	}

	// Either endpoint reveals a copy. History has already checked visibility.
	if checkVisibility && !canConfigure(source) {
		target, err := s.jobServerPermissions(ctx, p, job.TargetServerID)
		if err != nil {
			return JobActions{}, err
		}

		if !canConfigure(target) {
			return JobActions{}, repository.ErrAccessNotFound
		}
	}

	if !actions.CanRetry && !actions.CanCancel || !CanCopyFiles(source) || !p.Allows(accessperm.ServersCreate) {
		return JobActions{}, nil
	}

	allowed, err := s.CanProvision(ctx, p, job.TargetSparkID)
	if err != nil || !allowed {
		return JobActions{}, err
	}

	target, err := s.jobServerPermissions(ctx, p, job.TargetServerID)
	if err != nil || !canConfigure(target) {
		return JobActions{}, err
	}

	return actions, nil
}

// Missing endpoints confer no grants on retained copies.
func (s *AccessService) jobServerPermissions(ctx context.Context, p Principal, id string) ([]model.PermissionID, error) {
	grants, err := s.ServerPermissions(ctx, p, id)
	if errors.Is(err, repository.ErrAccessNotFound) || errors.Is(err, ErrServerNotFound) {
		return nil, nil
	}

	return grants, err
}
