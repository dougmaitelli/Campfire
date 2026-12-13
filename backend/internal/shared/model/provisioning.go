package model

import (
	"maps"
	"slices"
)

// ProvisioningItem is the identity projection used for destination and template discovery.
type ProvisioningItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ProvisioningVariable describes a visible, editable input without disclosing its default.
type ProvisioningVariable struct {
	Name       string              `json:"name"`
	Required   bool                `json:"required" jsonschema:"The resolved value must be nonempty."`
	CanOmit    bool                `json:"can_omit" jsonschema:"If true, leaving this variable out satisfies its declared constraints."`
	Pattern    string              `json:"pattern,omitempty"`
	Validation *VariableValidation `json:"validation,omitempty"`
}

// ProvisioningPort is an actionable declaration, without descriptive text.
type ProvisioningPort struct {
	Container int             `json:"container"`
	Protocol  NetworkProtocol `json:"protocol"`
	Primary   bool            `json:"primary"`
}

// EmberChoices is a provisioning allowlist, not a serialized Ember definition.
type EmberChoices struct {
	ProvisioningItem
	Images         []string               `json:"images" jsonschema:"Exact declared image references, not display labels."`
	RequiredPorts  []ProvisioningPort     `json:"required_ports"`
	Variables      []ProvisioningVariable `json:"variables" jsonschema:"Constraints for visible editable inputs; no current values or defaults."`
	StartupChoices []string               `json:"startup_choices" jsonschema:"Declared selection names, never command bodies. If more than one exists, choose one explicitly."`
}

// ProvisioningChoices returns only the inputs available to a server creator.
func (e Ember) ProvisioningChoices() EmberChoices {
	out := EmberChoices{
		ProvisioningItem: ProvisioningItem{ID: e.ID, Name: e.Name},
		Images:           slices.Compact(slices.Sorted(maps.Values(e.Images))),
		RequiredPorts:    make([]ProvisioningPort, len(e.RequiredPorts)),
		Variables:        []ProvisioningVariable{},
		StartupChoices:   slices.Sorted(maps.Keys(e.StartupCommands)),
	}
	if out.StartupChoices == nil {
		out.StartupChoices = []string{}
	}

	for i, port := range e.RequiredPorts {
		out.RequiredPorts[i] = ProvisioningPort{port.Container, port.Protocol, port.Primary}
	}

	for _, v := range e.Variables {
		if v.Editable && !v.Hidden {
			out.Variables = append(out.Variables, ProvisioningVariable{
				Name: v.Name, Required: v.Required, CanOmit: v.ValidateValue(v.Default) == nil,
				Pattern: v.Pattern, Validation: v.Validation,
			})
		}
	}

	return out
}
