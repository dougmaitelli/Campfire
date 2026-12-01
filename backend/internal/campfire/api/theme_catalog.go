package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Serialize once: this public resource also serves the login and status pages.
func (a *API) themeCatalogHandler() http.HandlerFunc {
	data, err := json.Marshal(a.themeCatalog.Entries())
	if err != nil {
		panic(err)
	}

	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", tag)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "themes.json", time.Time{}, bytes.NewReader(data))
	}
}
