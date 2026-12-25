package api

import (
	"net/http"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func (a *API) transfers(w http.ResponseWriter) *service.TransferService {
	if a.lifecycle == nil || a.transferService == nil || a.jobs == nil {
		writeMessage(w, http.StatusServiceUnavailable, transfersUnavailable, nil)
		return nil
	}

	return a.transferService
}

func (a *API) beginTransfer(w http.ResponseWriter, r *http.Request) {
	if !currentUser(r).CanManageTransfers() {
		writeError(w, repository.ErrAccessDenied)
		return
	}

	transfers := a.transfers(w)
	if transfers == nil {
		return
	}

	var input struct {
		TargetSparkID string             `json:"target_spark_id"`
		Ports         []model.ServerPort `json:"ports"`
	}
	if !decodeRequest(w, r, &input, 16384) {
		return
	}

	item, err := transfers.Begin(r.Context(), r.PathValue("id"), input.TargetSparkID, input.Ports)
	if err != nil {
		writeError(w, err)
		return
	}

	job, err := a.jobs.HistoryItem(r.Context(), item.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	progress, err := a.publicJob(r, job)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusAccepted, progress)
}
