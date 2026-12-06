package validation_test

import (
	"errors"
	"testing"

	"campfire/internal/shared/validation"
)

func TestCatalogKeyIsIndependentOfRenderedText(t *testing.T) {
	category := errors.New("invalid definition")
	// The field name is user input even though it looks exactly like a message ID.
	const field = "snippet.name_taken"

	m := validation.Detail(category, "definition.duplicate_key", field)
	if !errors.Is(m, category) || m.Error() != `invalid definition: duplicate definition key "snippet.name_taken"` {
		t.Fatal(m)
	}

	catalog := map[string]string{"definition.duplicate_key": "[DUPLICATE %q]", field: "[NOT AN ARGUMENT]"}
	if got := m.Translate(catalog, nil); got != `[DUPLICATE "snippet.name_taken"]` {
		t.Fatal(got)
	}
	// Rewording a template changes the rendering, not the diagnostic or its callers.
	catalog["definition.duplicate_key"] = "[REPEATED %q]"
	if got := m.Translate(catalog, nil); got != `[REPEATED "snippet.name_taken"]` {
		t.Fatal(got)
	}
}
