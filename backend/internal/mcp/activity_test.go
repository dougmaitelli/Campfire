package mcp

import (
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestActivityToolFilterQuery(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		want := url.Values{"page": {"1"}, "page_size": {"20"}}

		if r.URL.Path == "/api/v1/servers/filtered/activity" {
			for k, v := range map[string]string{"kind": "game", "state": "active", "type": "joined", "search": "A&B", "from": "15", "to": "42", "data.player": "a+b"} {
				want.Set(k, v)
			}
		}

		if !reflect.DeepEqual(q, want) || r.Method != "GET" || (r.URL.Path != "/api/v1/servers/s/activity" && r.URL.Path != "/api/v1/servers/filtered/activity") {
			t.Errorf("unexpected activity request: %s %s", r.Method, r.URL)
		}

		_, _ = io.WriteString(w, `{"items":[{"key":"game_event:42","kind":"game","title":"Joined","created_at":17}],"pagination":{"page":1,"page_size":20,"total_items":1,"total_pages":1}}`)
	})
	for _, args := range []map[string]any{
		{"server_id": "s"},
		{"server_id": "filtered", "kind": "game", "state": "active", "type": "joined", "search": "A&B", "from": 15, "to": 42, "data": map[string]string{"player": "a+b"}},
	} {
		page := resultObject[pageResult[activitySummary]](t, callTool(t, client, "list_server_activity", args))
		if len(page.Items) != 1 || page.Items[0].Key != "game_event:42" {
			t.Fatalf("unexpected activity page: %+v", page)
		}
	}
}

func TestActivityDetailRedactionAndIdentity(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/servers/s/activity/job:abc-42":
			_, _ = io.WriteString(w, `{"key":"job:abc-42","kind":"job","state":"running","title":"transfer","destination":"PRIVATE_SENTINEL","job":{"step":"copying","status":"running","waiting_for_sparks":["source","destination"],"transferred_bytes":15,"total_bytes":42,"error":"PRIVATE_SENTINEL","finished_at":null,"data":{"password":"PRIVATE_SENTINEL"}}}`)
		case "/api/v1/servers/s/activity/operation:private":
			http.NotFound(w, r)
		case "/api/v1/servers/s/activity/operation:wrong":
			_, _ = io.WriteString(w, `{"key":"operation:other","kind":"operation"}`)
		default:
			t.Errorf("unsafe key reached panel: %s", r.URL)
		}
	})
	call := func(key string) map[string]string { return map[string]string{"server_id": "s", "key": key} }

	out := resultObject[activityDetail](t, callTool(t, client, "get_server_activity", call("job:abc-42")))
	if out.State != "running" || out.Job == nil || out.Job.Step != "copying" || !slices.Equal(out.Job.WaitingForSparks, []opaqueID{"source", "destination"}) || out.Job.TransferredBytes != 15 || out.Job.TotalBytes != 42 || out.Job.FinishedAt != nil {
		t.Fatalf("incorrect activity detail: %+v", out)
	}

	for _, key := range []string{"operation:private", "operation:wrong", "unknown:id", "job:", "job:../s", "job:%2Fother", "job:a?x", "game_event:0", "game_event:bad", "notification:01", "integration_message:9223372036854775808", "job:" + strings.Repeat("x", 253)} {
		if !callTool(t, client, "get_server_activity", call(key)).IsError {
			t.Errorf("entry %q unexpectedly returned", key)
		}
	}
}

func TestAuditToolSafePage(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		want := url.Values{"action": {"server.start"}, "target": {"server:abc"}, "page": {"2"}, "page_size": {"1"}}
		if r.Method != "GET" || r.URL.Path != "/api/v1/audit" || !reflect.DeepEqual(r.URL.Query(), want) {
			t.Errorf("unexpected audit request: %s %s", r.Method, r.URL)
		}

		_, _ = io.WriteString(w, `{"items":[{"id":"a2","user_id":null,"user":{"password":"PRIVATE_SENTINEL"},"username":"operator","api_token_id":4,"action":"server.start","target":"server:abc","outcome":"denied","status":403,"created_at":67,"request":"PRIVATE_SENTINEL"}],"pagination":{"page":2,"page_size":1,"total_pages":3,"total_items":3}}`)
	})
	page := resultObject[pageResult[auditSummary]](t, callTool(t, client, "list_audit", map[string]any{"action": "server.start", "target": "server:abc", "page": 2, "page_size": 1}))

	want := auditSummary{ID: "a2", Username: "operator", APITokenID: 4, Action: "server.start", Target: "server:abc", Outcome: "denied", Status: 403, CreatedAt: 67}
	if len(page.Items) != 1 || page.Items[0] != want || page.Pagination != (pageMetadata{2, 1, 3, 3}) {
		t.Fatalf("unexpected audit page: %+v", page)
	}
}
