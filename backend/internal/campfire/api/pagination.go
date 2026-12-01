package api

import (
	"net/http"

	"campfire/internal/campfire/pagination"
)

func pageRequest(w http.ResponseWriter, r *http.Request) (pagination.Request, bool) {
	request, err := pagination.Parse(r.URL.Query())
	if err != nil {
		writeValidation(w, "pagination.input", err)
		return request, false
	}

	return request, true
}
