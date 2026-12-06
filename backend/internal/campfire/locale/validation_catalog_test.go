package locale

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Validate call sites against English once, then compare each translation with
// the English contract. Arguments such as filenames are never catalog keys.
func TestValidationCatalogs(t *testing.T) {
	source := bundled.catalogs[English]
	checkValidationCatalog(t, source.Validation)

	for lang, c := range bundled.catalogs {
		if lang == English {
			continue
		}

		t.Run(lang, func(t *testing.T) {
			checkCatalogKeys(t, source.Validation, c.Validation)
			checkCatalogKeys(t, source.Messages, c.Messages)
			checkCatalogKeys(t, source.Conditions, c.Conditions)
		})
	}
}

func checkCatalogKeys(t *testing.T, source, target map[string]string) {
	t.Helper()

	verbs := regexp.MustCompile(`%[vdsq%]`)
	for key, original := range source {
		if value := target[key]; value == "" || !slices.Equal(verbs.FindAllString(original, -1), verbs.FindAllString(value, -1)) {
			t.Errorf("missing translation or changed format arguments for %q", key)
		}
	}

	for key := range target {
		if _, ok := source[key]; !ok {
			t.Errorf("unknown message key %q", key)
		}
	}
}

func checkValidationCatalog(t *testing.T, catalog map[string]string) {
	t.Helper()

	seen := map[string]bool{}
	files := token.NewFileSet()
	stableKey := regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	verbs := regexp.MustCompile(`%[vdsq%]`)

	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		f, err := parser.ParseFile(files, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}

		pkg := ""

		for _, imp := range f.Imports {
			if imp.Path.Value == `"campfire/internal/shared/validation"` {
				pkg = "validation"
				if imp.Name != nil {
					pkg = imp.Name.Name
				}

				break
			}
		}

		if pkg == "" {
			return nil
		}

		f, err = parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}

		ast.Inspect(f, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}

			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}

			name, ok := sel.X.(*ast.Ident)
			if !ok || name.Name != pkg {
				return true
			}

			index := 0

			switch sel.Sel.Name {
			case "New":
			case "Failure", "Detail":
				index = 1
			default:
				return true
			}

			lit, ok := call.Args[index].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("%s: validation key must be a literal", files.Position(call.Pos()))
				return true
			}

			key, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Error(err)
				return true
			}

			seen[key] = true

			template := catalog[key]
			if !stableKey.MatchString(key) || template == "" {
				t.Errorf("%s: invalid or missing English validation key %q", files.Position(call.Pos()), key)
				return true
			}

			arguments := slices.DeleteFunc(verbs.FindAllString(template, -1), func(verb string) bool { return verb == "%%" })
			if len(arguments) != len(call.Args)-index-1 {
				t.Errorf("%s: %q expects %d format arguments, got %d", files.Position(call.Pos()), key, len(arguments), len(call.Args)-index-1)
			}

			return true
		})

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for key := range catalog {
		if !seen[key] {
			t.Errorf("unused validation key: %s", key)
		}
	}
}
