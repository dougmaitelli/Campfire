package api

import (
	"net/http"
	"strconv"
)

func (a *API) listSSHKeys(w http.ResponseWriter, r *http.Request) {
	items, err := a.auth.SSHKeys(r.Context(), currentUser(r))
	if err != nil {
		writeAuthError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, items)
}
func (a *API) addSSHKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string `json:"name"`
		PublicKey string `json:"public_key"`
	}
	if !decodeRequest(w, r, &in, 16<<10) {
		return
	}

	key, err := a.auth.AddSSHKey(r.Context(), currentUser(r), in.Name, in.PublicKey)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	auditDetail(r, "ssh-key.add", "ssh-key:"+strconv.FormatInt(key.ID, 10))
	writeJSON(w, http.StatusCreated, key)
}
func (a *API) revokeSSHKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathNumber(w, r, "keyID")
	if !ok {
		return
	}

	if err := a.auth.RevokeSSHKey(r.Context(), currentUser(r), id); err != nil {
		writeAuthError(w, err)
		return
	}

	auditDetail(r, "ssh-key.revoke", "ssh-key:"+strconv.FormatInt(id, 10))
	w.WriteHeader(http.StatusNoContent)
}
