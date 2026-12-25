package api

import (
	"net/http"
	"slices"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

// jobProgress is the public projection, not the stored workflow checkpoint.
type jobProgress struct {
	ID               string          `json:"id"`
	Type             model.JobType   `json:"type"`
	SourceServerID   string          `json:"source_server_id"`
	TargetServerID   string          `json:"target_server_id"`
	SourceSparkID    string          `json:"source_spark_id"`
	TargetSparkID    string          `json:"target_spark_id"`
	Status           model.JobStatus `json:"status"`
	Step             model.JobStep   `json:"step"`
	TransferredBytes int64           `json:"transferred_bytes"`
	TotalBytes       int64           `json:"total_bytes"`
	Error            string          `json:"error"`
	CreatedAt        int64           `json:"created_at"`
	UpdatedAt        int64           `json:"updated_at"`
	FinishedAt       *int64          `json:"finished_at"`
	SourceName       string          `json:"source_name"`
	TargetName       string          `json:"target_name"`
	SourceSparkName  string          `json:"source_spark_name"`
	TargetSparkName  string          `json:"target_spark_name"`
	CanRetry         bool            `json:"can_retry"`
	CanCancel        bool            `json:"can_cancel"`
	WaitingForSparks []string        `json:"waiting_for_sparks"`
}

func (a *API) jobStore(w http.ResponseWriter) *repository.JobRepository {
	if a.jobs == nil {
		writeError(w, service.ErrDeploymentUnavailable)
	}

	return a.jobs
}

func (a *API) publicJob(r *http.Request, job repository.JobHistory) (jobProgress, error) {
	actions, err := a.access.JobActions(r.Context(), currentUser(r), job.ServerJob)
	if err != nil {
		return jobProgress{}, err
	}

	item := jobProgress{
		ID:               job.ID,
		Type:             job.Type,
		SourceServerID:   job.SourceServerID,
		TargetServerID:   job.TargetServerID,
		SourceSparkID:    job.SourceSparkID,
		TargetSparkID:    job.TargetSparkID,
		Status:           job.Status,
		Step:             job.Step,
		TransferredBytes: job.TransferredBytes,
		TotalBytes:       job.TotalBytes,
		Error:            job.Error,
		CreatedAt:        job.CreatedAt,
		UpdatedAt:        job.UpdatedAt,
		FinishedAt:       job.FinishedAt,
		SourceName:       job.SourceName,
		TargetName:       job.TargetName,
		SourceSparkName:  job.SourceSparkName,
		TargetSparkName:  job.TargetSparkName,
		CanRetry:         actions.CanRetry,
		CanCancel:        actions.CanCancel,
		WaitingForSparks: []string{},
	}
	if a.sparks != nil {
		item.WaitingForSparks = a.sparks.JobWaitingFor(job.ServerJob)
	}

	return item, nil
}

func (a *API) listJobs(w http.ResponseWriter, r *http.Request) {
	serverID := r.PathValue("id")
	if serverID == "" && !currentUser(r).UnrestrictedAdmin() {
		writeMessage(w, http.StatusForbidden, adminRequired, nil)
		return
	}

	store := a.jobStore(w)
	if store == nil {
		return
	}

	types := make([]model.JobType, 0, 2)

	filter := repository.JobFilter{}
	if serverID == "" {
		filter.Type = model.JobType(r.URL.Query().Get("type"))
		filter.Status = model.JobStatus(r.URL.Query().Get("status"))

		if filter.Type != "" && filter.Type != model.JobCopy && filter.Type != model.JobTransfer ||
			filter.Status != "" && !slices.Contains(model.JobStatuses(), filter.Status) {
			writeMessage(w, http.StatusBadRequest, invalidJobFilter, nil)
			return
		}
	} else {
		grants, err := a.access.ServerPermissions(r.Context(), currentUser(r), serverID)
		if err != nil {
			writeError(w, err)
			return
		}

		types = currentUser(r).JobHistoryTypes(grants)
	}

	request, ok := pageRequest(w, r)
	if !ok {
		return
	}

	page, err := store.Page(r.Context(), serverID, types, filter, request)
	jobs := page.Items

	if err != nil {
		writeError(w, err)
		return
	}

	items := make([]jobProgress, 0, len(jobs))
	for _, job := range jobs {
		item, err := a.publicJob(r, job)
		if err != nil {
			writeError(w, err)
			return
		}

		items = append(items, item)
	}

	writeJSON(w, http.StatusOK, pagination.Page[jobProgress]{Items: items, Pagination: page.Pagination})
}

func (a *API) retryJob(w http.ResponseWriter, r *http.Request)  { a.changeJob(w, r, false) }
func (a *API) cancelJob(w http.ResponseWriter, r *http.Request) { a.changeJob(w, r, true) }

func (a *API) changeJob(w http.ResponseWriter, r *http.Request, cancel bool) {
	store := a.jobStore(w)
	if store == nil {
		return
	}

	var input struct{}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	job, err := store.Get(r.Context(), r.PathValue("jobID"))
	if err != nil {
		writeError(w, err)
		return
	}

	if err := a.access.CheckJobChange(r.Context(), currentUser(r), job, cancel); err != nil {
		writeError(w, err)
		return
	}

	if err := store.Change(r.Context(), job.ID, cancel); err != nil {
		writeError(w, err)
		return
	}

	history, err := store.HistoryItem(r.Context(), job.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	item, err := a.publicJob(r, history)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "server:"+history.TargetServerID)
	writeJSON(w, http.StatusAccepted, item)
}
