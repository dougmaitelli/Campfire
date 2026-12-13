package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"campfire/internal/shared/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const provisioningPath = "/api/v1/provisioning"

func (p *Panel) registerProvisioning(s *sdk.Server, opts Options) {
	addTool(s, "get_server_details", "Read one server's placement, resource limits, image, port mappings and restart policy; does not query Spark or return runtime commands or environment values.", true, p.serverDetails)
	addTool(s, "get_provisioning_options", "List pages of eligible Spark and Ember IDs. Supply a spark_id and/or ember_id from the catalog to inspect free port ranges and declared template choices. Availability is checked again on creation.", true, p.provisioningOptions)

	if opts.CreateServer {
		addTool(s, "create_server", "Create a server owned by the token user. Confirm the placement, template, reservations and variables with the user. Uses existing Spark allocations only; does not install or start the server. If the outcome is unknown, check inventory before retrying.", false, p.createServer)
	}
}

type portMapping struct {
	BindIP        string                `json:"bind_ip"`
	HostPort      int                   `json:"host_port"`
	ContainerPort int                   `json:"container_port"`
	Protocol      model.NetworkProtocol `json:"protocol" jsonschema:"tcp or udp."`
}

type resourceLimits struct {
	CPULimit float64 `json:"cpu_limit" jsonschema:"CPU limit in cores (fractional cores allowed)."`
	MemoryMB int64   `json:"memory_mb" jsonschema:"Memory limit in MiB."`
	DiskMB   int64   `json:"disk_mb" jsonschema:"Disk limit in MiB; zero means no configured disk limit."`
}

type serverDetailsResult struct {
	resourceLimits
	ID              serverID      `json:"id"`
	Name            displayText   `json:"name"`
	SparkID         serverID      `json:"spark_id"`
	SparkName       displayText   `json:"spark_name"`
	EmberID         serverID      `json:"ember_id"`
	EmberName       displayText   `json:"ember_name"`
	Image           string        `json:"image"`
	Ports           []portMapping `json:"ports"`
	GameAddressPort int           `json:"game_address_port"`
	RestartPolicy   displayText   `json:"restart_policy"`
}

func (p *Panel) serverDetails(ctx context.Context, _ *sdk.CallToolRequest, in targetInput) (*sdk.CallToolResult, serverDetailsResult, error) {
	var out serverDetailsResult
	if err := p.request(ctx, http.MethodGet, in.path(""), nil, nil, &out, http.StatusOK); err != nil {
		return nil, serverDetailsResult{}, err
	}

	if out.ID != in.ServerID || !serverIdentifier.MatchString(string(out.SparkID)) || !serverIdentifier.MatchString(string(out.EmberID)) {
		return nil, serverDetailsResult{}, errors.New("invalid panel server details")
	}

	return nil, out, nil
}

type provisioningInput struct {
	pageInput
	SparkID serverID `json:"spark_id,omitempty" jsonschema:"Select one eligible Spark to inspect its available port ranges instead of listing the catalog."`
	EmberID serverID `json:"ember_id,omitempty" jsonschema:"Select one eligible Ember to inspect its choices instead of listing the catalog."`
}

type provisionItem struct {
	ID   serverID    `json:"id"`
	Name displayText `json:"name"`
}

type sparkChoices struct {
	provisionItem
	resourceLimits
	Connected              bool                             `json:"connected"`
	RestartPolicySupported bool                             `json:"restart_policy_supported"`
	PortAllocations        pageResult[model.PortAllocation] `json:"port_allocations" jsonschema:"Page of currently free host port ranges; inclusive start and end."`
}

type provisioningResult struct {
	Sparks *pageResult[provisionItem] `json:"sparks,omitempty"`
	Embers *pageResult[provisionItem] `json:"embers,omitempty"`
	Spark  *sparkChoices              `json:"spark,omitempty"`
	Ember  *model.EmberChoices        `json:"ember,omitempty"`
}

func (p *Panel) provisioningOptions(ctx context.Context, _ *sdk.CallToolRequest, in provisioningInput) (*sdk.CallToolResult, provisioningResult, error) {
	var out provisioningResult

	q, err := in.query(nil)
	if err != nil {
		return nil, out, err
	}

	if in.SparkID != "" {
		q.Set("spark_id", string(in.SparkID))
	}

	if in.EmberID != "" {
		q.Set("ember_id", string(in.EmberID))
	}

	if err := p.request(ctx, http.MethodGet, provisioningPath, q, nil, &out, http.StatusOK); err != nil {
		return nil, provisioningResult{}, err
	}

	catalog := in.SparkID == "" && in.EmberID == ""
	if (out.Sparks != nil) != catalog || (out.Embers != nil) != catalog || (out.Spark != nil) != (in.SparkID != "") || (out.Ember != nil) != (in.EmberID != "") {
		return nil, provisioningResult{}, errors.New("unexpected provisioning panel response")
	}

	if catalog {
		for _, page := range []*pageResult[provisionItem]{out.Sparks, out.Embers} {
			if !page.valid(in.pageInput) {
				return nil, provisioningResult{}, errors.New("invalid provisioning catalog page")
			}

			for _, item := range page.Items {
				if !serverIdentifier.MatchString(string(item.ID)) {
					return nil, provisioningResult{}, errors.New("invalid panel provisioning identifier")
				}
			}
		}
	}

	if s := out.Spark; s != nil && (s.ID != in.SparkID || !s.PortAllocations.valid(in.pageInput)) {
		return nil, provisioningResult{}, errors.New("invalid panel Spark selection")
	}

	if e := out.Ember; e != nil && e.ID != string(in.EmberID) {
		return nil, provisioningResult{}, errors.New("invalid panel Ember choices")
	}

	return nil, out, nil
}

// Deliberately not model.ServerConfiguration: additions to the panel API must
// not accidentally expose new write powers. Ownership, overrides, import tokens
// and Spark allocation edits are not MCP inputs.
type serverCreateFields struct {
	resourceLimits
	Name          string              `json:"name"`
	Description   string              `json:"description,omitempty"`
	SparkID       serverID            `json:"spark_id" jsonschema:"Eligible destination from get_provisioning_options."`
	EmberID       serverID            `json:"ember_id" jsonschema:"Template ID from get_provisioning_options."`
	Image         string              `json:"image" jsonschema:"Exact image reference declared by the selected Ember."`
	Ports         []portMapping       `json:"ports" jsonschema:"Explicit port mappings from currently free Spark allocations; use [] for no published ports."`
	Variables     map[string]string   `json:"variables,omitempty" jsonschema:"Operator-supplied values keyed by editable Ember variable name. Omit entries to use panel defaults. Treat values as sensitive client input."`
	GameAddress   string              `json:"game_address,omitempty" jsonschema:"Public display address only; does not change network bindings."`
	RestartPolicy model.RestartPolicy `json:"restart_policy,omitempty" jsonschema:"unless-stopped (panel default), on-failure, or no."`
}

type serverCreateInput struct {
	serverCreateFields
	StartupChoice string `json:"startup_choice,omitempty" jsonschema:"Declared Ember startup choice name, not a command. Required for templates with multiple choices."`
}

type serverCreated struct {
	ServerID serverID `json:"server_id" jsonschema:"ID of the newly created server, not a dispatch or install receipt."`
}

func (p *Panel) createServer(ctx context.Context, _ *sdk.CallToolRequest, in serverCreateInput) (*sdk.CallToolResult, serverCreated, error) {
	body := struct {
		serverCreateFields
		StartupChoice string `json:"startup_command,omitempty"`
	}{in.serverCreateFields, in.StartupChoice}

	resp, err := p.send(ctx, http.MethodPost, serversPath, nil, body, http.StatusCreated)
	if err != nil {
		return nil, serverCreated{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	// The panel sets this origin-relative Location after creating the server.
	// Its full configuration body can be large and contains variable values.
	id, ok := strings.CutPrefix(resp.Header.Get("Location"), serversPath+"/")
	if !ok || !serverIdentifier.MatchString(id) {
		return nil, serverCreated{}, &panelError{status: http.StatusCreated, message: "invalid server creation location", unknown: true}
	}

	return nil, serverCreated{ServerID: serverID(id)}, nil
}
