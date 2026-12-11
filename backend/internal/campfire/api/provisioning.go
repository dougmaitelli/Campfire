package api

import (
	"net/http"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"
)

type provisioningSpark struct {
	model.ProvisioningItem
	Connected              bool                                  `json:"connected"`
	RestartPolicySupported bool                                  `json:"restart_policy_supported"`
	CPULimit               float64                               `json:"cpu_limit"`
	MemoryMB               int64                                 `json:"memory_mb"`
	DiskMB                 int64                                 `json:"disk_mb"`
	PortAllocations        pagination.Page[model.PortAllocation] `json:"port_allocations"`
}

func (a *API) provisioningPage(w http.ResponseWriter, r *http.Request) {
	page, ok := pageRequest(w, r)
	if !ok {
		return
	}

	q := r.URL.Query()
	for _, key := range []string{"spark_id", "ember_id"} {
		if ids, present := q[key]; present && (len(ids) != 1 || ids[0] == "") {
			writeError(w, repository.ErrAccessInput)
			return
		}
	}

	ctx, user := r.Context(), currentUser(r)

	sparkID, emberID := q.Get("spark_id"), q.Get("ember_id")
	if sparkID == "" && emberID == "" {
		sparks, err := a.sparks.ProvisioningCatalog(ctx, user, page)
		if err != nil {
			writeError(w, err)
			return
		}

		embers, err := a.embers.ProvisioningCatalog(ctx, page)
		if err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, struct {
			Sparks pagination.Page[model.ProvisioningItem] `json:"sparks"`
			Embers pagination.Page[model.ProvisioningItem] `json:"embers"`
		}{sparks, embers})

		return
	}

	var selected struct {
		Spark *provisioningSpark  `json:"spark,omitempty"`
		Ember *model.EmberChoices `json:"ember,omitempty"`
	}

	if sparkID != "" {
		spark, err := a.sparks.ProvisioningSpark(ctx, user, sparkID)
		if err != nil {
			writeError(w, err)
			return
		}

		ports := spark.PortAllocations
		start := min((page.Page-1)*page.Size, len(ports))
		selected.Spark = &provisioningSpark{
			ProvisioningItem: model.ProvisioningItem{ID: spark.ID, Name: spark.Name},
			Connected:        spark.Connected, RestartPolicySupported: spark.RestartPolicySupported,
			CPULimit: spark.CPULimit, MemoryMB: spark.MemoryMB, DiskMB: spark.DiskMB,
			PortAllocations: pagination.New(ports[start:start+min(page.Size, len(ports)-start)], page, int64(len(ports))),
		}
	}

	if emberID != "" {
		ember, err := a.embers.ProvisioningChoices(ctx, emberID)
		if err != nil {
			writeError(w, err)
			return
		}

		selected.Ember = &ember
	}

	writeJSON(w, http.StatusOK, selected)
}
