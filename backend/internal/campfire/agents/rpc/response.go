// Package rpc checks typed Spark replies at the panel boundary, after
// transport-specific session and command correlation.
package rpc

import (
	"errors"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Prune returns the cleanup counts after checking that none are negative.
func Prune(response protocol.CommandResponse, err error) (model.PruneResult, error) {
	if err != nil {
		return model.PruneResult{}, err
	}

	if response.Prune == nil || response.Prune.Containers < 0 || response.Prune.Images < 0 || response.Prune.Volumes < 0 {
		return model.PruneResult{}, errors.New("invalid Spark prune acknowledgement")
	}

	return *response.Prune, nil
}

// Update verifies that Spark acknowledged the requested update version.
func Update(response protocol.CommandResponse, err error, version string) error {
	if err != nil {
		return err
	}

	if response.SparkVersion != version {
		return errors.New("invalid Spark update acknowledgement")
	}

	return nil
}

// Reinstall verifies that Spark acknowledged the requested reinstall version.
func Reinstall(response protocol.CommandResponse, err error, version string) error {
	if err != nil {
		return err
	}

	if response.SparkVersion != version {
		return errors.New("invalid Spark reinstall acknowledgement")
	}

	return nil
}

// Job checks the job and server identities and validates transfer bounds.
func Job(response protocol.CommandResponse, err error, id, server string) (model.JobResult, error) {
	if err != nil {
		return model.JobResult{}, err
	}

	if response.Job == nil || response.Job.ID != id || response.Job.ServerID != server || len(response.Job.Data) > model.FileLimit || response.Job.Size < 0 || response.Job.Size > 100<<30 || response.Job.Offset < 0 || response.Job.Offset > response.Job.Size || len(response.Job.Error) > 1024 {
		return model.JobResult{}, errors.New("invalid transfer response")
	}

	return *response.Job, nil
}

// Files checks the target server and translates command failures into file errors.
func Files(response protocol.CommandResponse, err error, server string) (model.FileResult, error) {
	if err != nil {
		var failure *protocol.CommandError
		if errors.As(err, &failure) {
			return model.FileResult{}, &model.FileError{Code: model.FileErrorCode(failure.Code), Message: failure.Message}
		}

		return model.FileResult{}, err
	}

	if response.Files == nil || response.Files.ServerID != server {
		return model.FileResult{}, errors.New("invalid file response")
	}

	return *response.Files, nil
}

// Status returns the runtime status for the requested server.
func Status(response protocol.CommandResponse, err error, server string) (model.RuntimeStatus, error) {
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if response.Status == nil || response.Status.ServerID != server {
		return model.RuntimeStatus{}, errors.New("invalid runtime response")
	}

	return *response.Status, nil
}

// Receipt checks the target server and the length of the acknowledged revision.
func Receipt(result protocol.CommandResponse, err error, server string) (model.ConfigurationReceipt, error) {
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if result.Receipt == nil || result.Receipt.ServerID != server || len(result.Receipt.Revision) != 64 {
		return model.ConfigurationReceipt{}, errors.New("invalid configuration acknowledgement")
	}

	return *result.Receipt, nil
}

// Diagnostics requires a sample with a positive Spark clock reading.
func Diagnostics(r protocol.CommandResponse, err error) (*model.SparkDiagnostics, error) {
	if err != nil {
		return nil, err
	}

	if r.Diagnostics == nil || r.Diagnostics.ClockMS <= 0 {
		return nil, errors.New("invalid Spark diagnostics response")
	}

	return r.Diagnostics, nil
}
