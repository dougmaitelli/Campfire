package database

import (
	"regexp"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

// Inspect the resolved schema so implicit, composite and expression indexes all
// follow the same rule, without inspecting historical migration names.
func TestIndexNaming(t *testing.T) {
	var cache sync.Map

	snake := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

	for _, model := range baselineModels() {
		s, err := schema.Parse(model, &cache, schema.NamingStrategy{})
		if err != nil {
			t.Fatal(err)
		}

		for _, index := range s.ParseIndexes() {
			prefix := "idx_" + s.Table + "_"
			if index.Class == "UNIQUE" {
				prefix = "u" + prefix
			}

			if !strings.HasPrefix(index.Name, prefix) || !snake.MatchString(index.Name) {
				t.Errorf("%T: index %q must be named %s<columns_or_purpose> in snake_case", model, index.Name, prefix)
			}
		}
	}
}
