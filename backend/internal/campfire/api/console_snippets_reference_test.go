package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

// Replay the documented examples against the real router and a fresh database.
func TestConsoleSnippetReference(t *testing.T) {
	page, err := os.ReadFile("../../../../docs/api/servers.md")
	if err != nil {
		t.Fatal(err)
	}

	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)
	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	_, reader := createTestAPIToken(t, f.admin, `["server.view","server.console.read"]`)

	for _, method := range []string{"POST", "GET", "DELETE"} {
		path := "/servers/{id}/console/snippets"
		if method == "DELETE" {
			path += "/{snippet}"
		}

		route := method + " " + path
		_, rest, found := strings.Cut(string(page), "| `"+route+"`")
		row, _, _ := strings.Cut(rest, "\n")

		cells := strings.Split(row, "|")
		if !found || len(cells) != 6 {
			t.Fatalf("%s: expected scope, request, status and response in servers.md", route)
		}

		for i := range cells {
			cells[i] = strings.Trim(cells[i], " `")
		}

		scope, body, status, response := cells[1], cells[2], cells[3], cells[4]
		if body == "—" {
			body = ""
		}

		_, token := createTestAPIToken(t, f.admin, fmt.Sprintf(`["server.view",%q]`, scope))

		// The example creates the first snippet in an empty database.
		url := "/api/v1" + strings.NewReplacer("{id}", server.ID, "{snippet}", "1").Replace(path)
		expectAccess(t, bearerAPI(f.panel, reader), method, url, body, http.StatusForbidden)

		result := request(bearerAPI(f.panel, token), method, url, body)

		var got, want any
		if fmt.Sprint(result.Code) != status || json.Unmarshal(result.Body.Bytes(), &got) != nil ||
			json.Unmarshal([]byte(response), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %d %s; reference says %s %s", route, result.Code, result.Body, status, response)
		}
	}
}
