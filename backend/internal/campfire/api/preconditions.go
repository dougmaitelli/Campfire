package api

import (
	"net/http"
	"strconv"
)

// ifMatchRevision accepts one nonempty strong entity tag. Only an omitted
// header means no precondition; weak tags, wildcards and lists are invalid.
func ifMatchRevision(r *http.Request) (string, bool) {
	tags := r.Header.Values("If-Match")
	if len(tags) == 0 {
		return "", true
	}

	tag := tags[0]
	if len(tags) != 1 || len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return "", false
	}

	revision := tag[1 : len(tag)-1]
	for i := range len(revision) {
		if c := revision[i]; c <= ' ' || c == '"' || c == 0x7f {
			return "", false
		}
	}

	return revision, true
}

// numericIfMatch accepts a single quoted positive ID. Zero means no condition.
func numericIfMatch(r *http.Request) (int64, bool) {
	revision, ok := ifMatchRevision(r)
	if revision == "" {
		return 0, ok
	}

	if revision[0] < '1' || revision[0] > '9' {
		return 0, false
	}

	id, err := strconv.ParseInt(revision, 10, 64)

	return id, err == nil
}
