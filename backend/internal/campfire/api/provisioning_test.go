package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"
)

func TestProvisioningCatalogAndSelections(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("template-creator", database.UserRole)
	node, template, input := serverFixture(t, f.admin)
	input.Ports[0].HostPort = 25567
	expectAccess(t, f.admin, "POST", "/api/v1/servers", configJSON(t, input), http.StatusCreated)

	const endpoint = "/api/v1/provisioning"
	expectAccess(t, creator, "GET", endpoint+"?page=1", "", http.StatusForbidden)
	expectAccess(t, creator, "GET", endpoint+"?ember_id="+template.ID, "", http.StatusForbidden)
	expectAccess(t, f.admin, "POST", "/api/v1/sparks/"+node.ID+"/access/grants", `{"username":"template-creator","access_role_id":2}`, http.StatusNoContent)

	for _, config := range []string{`{"name":"Ungranted"}`, `{"name":"Disabled","disabled":true}`} {
		response := request(f.admin, "POST", "/api/v1/sparks", config)

		var other model.Spark
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &other) != nil {
			t.Fatal(response.Code, response.Body)
		}

		if other.Disabled {
			expectAccess(t, f.admin, "POST", "/api/v1/sparks/"+other.ID+"/access/grants", `{"username":"template-creator","access_role_id":2}`, http.StatusNoContent)
		}

		expectAccess(t, creator, "GET", endpoint+"?spark_id="+other.ID, "", http.StatusNotFound)
	}

	// Two valid large definitions exceed the MCP transport cap in aggregate, but
	// neither their descriptions nor any executable content belongs in discovery.
	store := repository.NewEmberRepository(f.db.ORM())

	const private = "PRIVATE_SENTINEL"

	large := template

	large.ID, large.Name, large.Description = "aa", "AA", strings.Repeat("x", 540<<10)
	if err := store.Create(t.Context(), large); err != nil {
		t.Fatal(err)
	}

	longName := "GAME_" + strings.Repeat("X", 530)
	image := "registry.example/" + strings.Repeat("path/", 110) + "game:latest"
	large.ID, large.Name = "zz", "ZZ"
	large.Images = map[string]string{"First": image, "Mirror": image}
	large.Startup = ""
	large.StartupCommands = map[string]string{"Stable": "echo " + private, "Beta": "echo beta"}

	large.Variables = []model.Variable{
		{Name: longName, Default: "https://example.com/" + private, Required: true, Editable: true, Pattern: "^https:", Validation: &model.VariableValidation{Type: model.VariableString, Format: model.VariableFormatURL, MinLength: new(10), MaxLength: new(100)}},
		{Name: "COUNT", Default: "99", Editable: true, Validation: &model.VariableValidation{Type: model.VariableInteger, Min: new(1.0), Max: new(10.0), Choices: []string{"1", "5"}}},
		{Name: "OPTIONAL", Editable: true, Validation: &model.VariableValidation{Type: model.VariableBoolean, Nullable: true}},
		{Name: private + "_LOCKED", Default: private},
		{Name: private + "_HIDDEN", Editable: true, Hidden: true, Default: private},
	}
	if err := large.Validate(); err != nil {
		t.Fatal(err)
	}

	if err := store.Create(t.Context(), large); err != nil {
		t.Fatal(err)
	}

	get := func(query string, result any) {
		t.Helper()

		resp := request(creator, "GET", endpoint+"?"+query, "")
		if resp.Code != http.StatusOK || resp.Body.Len() > 8192 || strings.Contains(resp.Body.String(), private) {
			t.Fatalf("unsafe projection for %s: status %d, bytes %d", query, resp.Code, resp.Body.Len())
		}

		if err := json.Unmarshal(resp.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}

	var catalog struct {
		Sparks pagination.Page[map[string]string]
		Embers pagination.Page[map[string]string]
	}
	get("page=1&page_size=1", &catalog)

	wantSparks := []map[string]string{{"id": node.ID, "name": node.Name}}

	wantEmbers := []map[string]string{{"id": "aa", "name": "AA"}}
	if catalog.Sparks.Pagination.TotalItems != 1 || !reflect.DeepEqual(catalog.Sparks.Items, wantSparks) || catalog.Embers.Pagination.TotalItems != 3 || !reflect.DeepEqual(catalog.Embers.Items, wantEmbers) {
		t.Fatalf("incorrect scoped first page: %+v", catalog)
	}

	var selected struct {
		Spark *struct {
			ID              string
			PortAllocations pagination.Page[model.PortAllocation] `json:"port_allocations"`
		}
		Ember *model.EmberChoices
	}
	get("ember_id=zz", &selected)

	e := selected.Ember
	if selected.Spark != nil || e == nil || e.ID != "zz" || !slices.Equal(e.Images, []string{image}) || !slices.Equal(e.StartupChoices, []string{"Beta", "Stable"}) || len(e.RequiredPorts) != 1 || !e.RequiredPorts[0].Primary || len(e.Variables) != 3 {
		t.Fatal("incorrect selected template projection", e)
	}

	wantVariables := []model.ProvisioningVariable{
		{Name: longName, Required: true, CanOmit: true, Pattern: "^https:", Validation: large.Variables[0].Validation},
		{Name: "COUNT", CanOmit: false, Validation: large.Variables[1].Validation},
		{Name: "OPTIONAL", CanOmit: true, Validation: large.Variables[2].Validation},
	}
	if !reflect.DeepEqual(e.Variables, wantVariables) {
		t.Fatalf("incorrect variable constraints or omission semantics: %+v", e.Variables)
	}

	selected.Ember = nil
	get("spark_id="+node.ID+"&page=2&page_size=1", &selected)

	if selected.Ember != nil || selected.Spark == nil || selected.Spark.ID != node.ID || selected.Spark.PortAllocations.Pagination.TotalItems != 2 || !slices.Equal(selected.Spark.PortAllocations.Items, []model.PortAllocation{{BindIP: "0.0.0.0", Start: 25568, End: 25570, Protocol: model.NetworkTCP}}) {
		t.Fatal("wrong free port range page", selected.Spark)
	}

	expectAccess(t, creator, "GET", endpoint+"?ember_id=unknown", "", http.StatusNotFound)
	expectAccess(t, creator, "GET", endpoint+"?spark_id=", "", http.StatusBadRequest)
	expectAccess(t, creator, "GET", endpoint+"?page_size=0", "", http.StatusBadRequest)
}
