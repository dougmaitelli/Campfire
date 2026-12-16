// Package serverview projects saved server configuration for panel clients.
package serverview

import (
	"slices"

	"campfire/internal/shared/model"
)

// EditorEmber omits hidden variable definitions and their defaults from server editors.
func EditorEmber(ember model.Ember) model.Ember {
	ember.Variables = slices.DeleteFunc(slices.Clone(ember.Variables), func(v model.Variable) bool { return v.Hidden })
	return ember
}

// Visible exposes readable configuration without hidden Ember variables.
func Visible(server model.Server, ember model.Ember) model.Server {
	if server.Permissions == nil {
		server.Permissions = []model.PermissionID{}
	}

	if server.Ports == nil {
		server.Ports = []model.ServerPort{}
	}

	variables := make(map[string]string)
	types := make(map[string]model.VariableType)

	for _, variable := range ember.Variables {
		if value, ok := server.Variables[variable.Name]; ok && !variable.Hidden {
			variables[variable.Name] = value
			if variable.Validation != nil {
				types[variable.Name] = variable.Validation.Type
			}
		}
	}

	server.Variables = variables
	server.VariableTypes = types
	// Both execution fingerprints include hidden values. Only the server
	// detail for runtime updaters may expose the desired revision.
	server.EmberHash = model.EmberHash(ember)
	server.DeploymentRevision = ""
	server.SavedataAvailable = len(ember.SavedataPaths) > 0
	server.ConsoleCommands = ember.SupportsConsoleCommands()

	return server
}
