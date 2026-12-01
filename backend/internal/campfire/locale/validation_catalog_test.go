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

// Check the authored templates, not rendered example messages. A filename or a
// provider's text must only ever be passed as an argument, never as the template.
func TestValidationCatalogs(t *testing.T) {
	for lang, catalog := range map[string]map[string]string{"pt": portugueseValidation} {
		t.Run(lang, func(t *testing.T) { checkValidationCatalog(t, catalog) })
	}
}

func checkValidationCatalog(t *testing.T, catalog map[string]string) {
	t.Helper()

	seen := map[string]bool{}
	files := token.NewFileSet()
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
				t.Errorf("%s: validation template must be a literal", files.Position(call.Pos()))
				return true
			}

			key, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Error(err)
				return true
			}

			seen[key] = true
			if translated := catalog[key]; translated == "" || !slices.Equal(verbs.FindAllString(key, -1), verbs.FindAllString(translated, -1)) {
				t.Errorf("%s: missing translation or changed format arguments for %q", files.Position(call.Pos()), key)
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
			t.Errorf("unused validation template: %s", key)
		}
	}
}
