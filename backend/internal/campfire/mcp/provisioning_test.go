package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func TestProvisioningDiscovery(t *testing.T) {
	image := "registry.example/" + strings.Repeat("path/", 110) + "game:latest"
	name := "GAME_" + strings.Repeat("X", 550)
	meta := `"pagination":{"page":2,"page_size":1,"total_pages":2,"total_items":2}`
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != provisioningPath {
			t.Errorf("unexpected provisioning request: %s %s", r.Method, r.URL)
		}

		switch r.URL.RawQuery {
		case "page=2&page_size=1":
			_, _ = io.WriteString(w, `{"sparks":{"items":[{"id":"s","name":"two"}],`+meta+`},"embers":{"items":[{"id":"e","name":"Game"}],`+meta+`}}`)
		case "ember_id=e&page=2&page_size=1&spark_id=s":
			_, _ = io.WriteString(w, `{"spark":{"id":"s","name":"two","connected":true,"restart_policy_supported":true,"cpu_limit":1.5,"memory_mb":1024,"disk_mb":5120,
			 "port_allocations":{"items":[{"bind_ip":"::","start":25565,"end":25590,"protocol":"tcp"}],`+meta+`},
			 "configured_port_allocations":[{"bind_ip":"PRIVATE_SENTINEL"}]},
			 "ember":{"id":"e","name":"Game","images":["`+image+`"],
			 "variables":[{"name":"`+name+`","required":true,"can_omit":true,"pattern":"^[0-9]+$","validation":{"type":"integer","min":10,"choices":["10","20"]},"default":"PRIVATE_SENTINEL"}],
			 "startup_choices":["Beta","Stable"],"installer":{"script":"PRIVATE_SENTINEL"},
			 "required_ports":[{"container":25565,"protocol":"tcp","primary":true,"description":"PRIVATE_SENTINEL"}]}}`)
		case "ember_id=e&page=2&page_size=1&spark_id=not-visible":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected query %s", r.URL.RawQuery)
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	in := map[string]any{"page": 2, "page_size": 1}

	catalog := resultObject[provisioningResult](t, callTool(t, client, "get_provisioning_options", in))
	if catalog.Sparks == nil || catalog.Embers == nil || !slices.Equal(catalog.Sparks.Items, []provisionItem{{"s", "two"}}) || !slices.Equal(catalog.Embers.Items, []provisionItem{{"e", "Game"}}) || catalog.Sparks.Pagination.TotalPages != 2 || catalog.Embers.Pagination.TotalItems != 2 || catalog.Ember != nil || catalog.Spark != nil {
		t.Fatalf("incorrect second page of choices: %+v", catalog)
	}

	in["spark_id"], in["ember_id"] = "s", "e"
	selected := resultObject[provisioningResult](t, callTool(t, client, "get_provisioning_options", in))

	s, e := selected.Spark, selected.Ember
	if s == nil || s.ID != "s" || s.CPULimit != 1.5 || s.MemoryMB != 1024 || s.DiskMB != 5120 || !s.Connected || !s.RestartPolicySupported || s.PortAllocations.Pagination.TotalPages != 2 || len(s.PortAllocations.Items) != 1 {
		t.Fatalf("invalid Spark selection: %+v", s)
	}

	range2 := s.PortAllocations.Items[0]
	if range2.BindIP != "::" || range2.Start != 25565 || range2.End != 25590 || range2.Protocol != "tcp" {
		t.Fatal("free bindings incorrectly projected", range2)
	}

	if e == nil || e.ID != "e" || !slices.Equal(e.Images, []string{image}) || !slices.Equal(e.RequiredPorts, []model.ProvisioningPort{{Container: 25565, Protocol: "tcp", Primary: true}}) || !slices.Equal(e.StartupChoices, []string{"Beta", "Stable"}) || len(e.Variables) != 1 {
		t.Fatalf("invalid operator choices: %+v", e)
	}

	v := e.Variables[0]
	if v.Name != name || !v.Required || !v.CanOmit || v.Pattern != "^[0-9]+$" || v.Validation == nil || v.Validation.Type != model.VariableInteger || v.Validation.Min == nil || *v.Validation.Min != 10 || !slices.Equal(v.Validation.Choices, []string{"10", "20"}) {
		t.Fatalf("missing declared constraints: %+v", v)
	}

	in["spark_id"] = "not-visible"
	if !callTool(t, client, "get_provisioning_options", in).IsError {
		t.Fatal("accepted Spark not in caller's eligible destinations")
	}
}

func TestGetServerDetails(t *testing.T) {
	image := "registry.example/" + strings.Repeat("path/", 110) + "game:latest"
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v1/servers/target" {
			t.Errorf("unexpected details request: %s %s", r.Method, r.URL)
		}

		_, _ = io.WriteString(w, `{"id":"target","name":"Game","spark_id":"s","spark_name":"Node","ember_id":"e","ember_name":"Template","restart_policy":"on-failure","image":"`+image+`","cpu_limit":0.5,"memory_mb":256,"disk_mb":2048,"ports":[{"bind_ip":"::","host_port":25566,"container_port":25565,"protocol":"udp"}],"game_address_port":25566,"variables":{"A":"PRIVATE_SENTINEL"},"startup_override":"PRIVATE_SENTINEL","startup_command":"PRIVATE_SENTINEL","permissions":["PRIVATE_SENTINEL"],"game_address":"PRIVATE_SENTINEL"}`)
	})

	got := resultObject[serverDetailsResult](t, callTool(t, client, "get_server_details", map[string]string{"server_id": "target"}))
	if got.ID != "target" || got.SparkID != "s" || got.EmberID != "e" || got.CPULimit != .5 || got.MemoryMB != 256 || got.DiskMB != 2048 || got.Image != image || got.RestartPolicy != "on-failure" || got.GameAddressPort != 25566 || len(got.Ports) != 1 || got.Ports[0].HostPort != 25566 || got.Ports[0].ContainerPort != 25565 {
		t.Fatalf("incorrect server configuration summary: %+v", got)
	}
}

func serverCreationArgs() map[string]any {
	return map[string]any{
		"name": "Second", "spark_id": "s", "ember_id": "e", "image": "alpine:3.22", "cpu_limit": 1.5, "memory_mb": 512., "disk_mb": 4096.,
		"ports":     []any{map[string]any{"bind_ip": "0.0.0.0", "host_port": 25566., "container_port": 25565., "protocol": "tcp"}},
		"variables": map[string]any{"SECONDS": "PRIVATE_SENTINEL"}, "game_address": "games.example.test", "startup_choice": "Stable", "restart_policy": "on-failure",
	}
}

func TestCreateServerPayloadAndReceipt(t *testing.T) {
	args := serverCreationArgs()
	client := toolsClientWithOptions(t, toolOptions{CreateServer: true}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != serversPath {
			t.Errorf("unexpected create request: %s %s", r.Method, r.URL)
		}

		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}

		want := serverCreationArgs()
		want["startup_command"] = want["startup_choice"]
		delete(want, "startup_choice")

		if !reflect.DeepEqual(got, want) {
			t.Error("panel payload differed from explicit reservations, variable values or named startup selection")
		}

		w.Header().Set("Location", serversPath+"/new-id")
		w.WriteHeader(http.StatusCreated)
		// Creation receipts must not depend on the size or contents of the configuration.
		_, _ = io.WriteString(w, `{"id":"new-id","variables":{"SETTING":"`+strings.Repeat("x", maxPanelResponse)+`"}}`)
	})

	out := resultObject[map[string]string](t, callTool(t, client, "create_server", args))
	if !reflect.DeepEqual(out, map[string]string{"server_id": "new-id"}) {
		t.Fatalf("invalid receipt: %v", out)
	}
}

func TestCreateServerRejectsOutOfScopeFields(t *testing.T) {
	client := toolsClientWithOptions(t, toolOptions{CreateServer: true}, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected panel request")
		w.WriteHeader(http.StatusBadRequest)
	})

	for _, field := range []string{"owner_user_id", "backup_token", "startup_command", "startup_override", "allocate_port_mappings", "install", "game_integration"} {
		args := serverCreationArgs()

		args[field] = "value"
		if !callTool(t, client, "create_server", args).IsError {
			t.Errorf("accepted unexpected field %s", field)
		}
	}
}

func TestCreateServerUnusableReceipt(t *testing.T) {
	for _, location := range []string{"", "/api/v1/servers/", "/api/v1/sparks/abc", "https://other.example/api/v1/servers/abc", serversPath + "/a/b", serversPath + "/..", serversPath + "/a%2Fb", serversPath + "/a?x", serversPath + "/a#x"} {
		client := toolsClientWithOptions(t, toolOptions{CreateServer: true}, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"PRIVATE_SENTINEL"}`)
		})
		result := callTool(t, client, "create_server", serverCreationArgs())

		data, err := json.Marshal(result.Content)
		if err != nil || !result.IsError || !strings.Contains(string(data), "outcome unknown") || strings.Contains(string(data), "PRIVATE_SENTINEL") {
			t.Fatalf("missing safe uncertainty on invalid receipt: %s (%v)", data, err)
		}
	}
}
