package model

// VisibleServer exposes readable configuration without hidden Ember variables.
func VisibleServer(server Server, ember Ember) Server {
	if server.Permissions == nil {
		server.Permissions = []PermissionID{}
	}
	if server.Ports == nil {
		server.Ports = []ServerPort{}
	}

	variables := make(map[string]string)
	types := make(map[string]VariableType)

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
	// The persisted hash fingerprints execution inputs, including hidden values.
	// Public views retain the Ember content identifier without exposing that hash.
	server.EmberHash = EmberHash(ember)
	server.SavedataAvailable = len(ember.SavedataPaths) > 0
	server.ConsoleCommands = ember.SupportsConsoleCommands()

	return server
}
