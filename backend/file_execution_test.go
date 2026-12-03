package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

// Check the wire constants themselves, not a second hand-maintained list. A
// new operation must choose an execution/publication policy before CI passes.
func TestEveryFileOperationHasExecutionPolicy(t *testing.T) {
	files, err := filepath.Glob("internal/shared/model/*.go")
	if err != nil {
		t.Fatal(err)
	}

	checked := 0

	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}

		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		for _, d := range f.Decls {
			decl, ok := d.(*ast.GenDecl)
			if !ok || decl.Tok != token.CONST {
				continue
			}

			for _, s := range decl.Specs {
				v, ok := s.(*ast.ValueSpec)
				if !ok {
					t.Fatalf("unexpected const specification in %s", name)
				}

				for i, id := range v.Names {
					typ, typed := v.Type.(*ast.Ident)
					if (!typed || typ.Name != "FileOperation") && !strings.HasPrefix(id.Name, "FileOperation") {
						continue
					}

					if i >= len(v.Values) {
						t.Fatalf("%s: expected explicit wire value", id.Name)
					}

					lit, ok := v.Values[i].(*ast.BasicLit)
					if !ok {
						t.Fatalf("%s: expected string literal", id.Name)
					}

					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}

					q := model.FileRequest{Operation: model.FileOperation(value)}
					if q.Execution() == model.FileUnclassified {
						t.Errorf("%s has no execution policy", id.Name)
					}

					checked++
				}
			}
		}
	}

	if checked == 0 {
		t.Fatal("no file operations found")
	}
}
