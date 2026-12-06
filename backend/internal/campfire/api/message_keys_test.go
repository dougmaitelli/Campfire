package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/service"
)

func TestFixedMessageKeysHaveEnglishText(t *testing.T) {
	en := locale.For(locale.English)

	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	files := token.NewFileSet()

	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}

		f, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}

			name, ok := c.Fun.(*ast.Ident)
			if !ok || name.Name != "localizedError" {
				return true
			}

			lit, ok := c.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("%s: fixed message requires a literal key", files.Position(c.Pos()))
				return true
			}

			key, err := strconv.Unquote(lit.Value)
			if err != nil || en.Text(key) == "" {
				t.Errorf("%s: missing English message %q", files.Position(c.Pos()), key)
			}

			return true
		})
	}
}

func TestDomainErrorCatalogWordingIsIndependent(t *testing.T) {
	registry, err := locale.Load(fstest.MapFS{"en.json": {Data: []byte(`{"messages":{"spark.prune":"[NEW WORDING]"}}`)}, "qaa.json": {Data: []byte(`{"messages":{"spark.prune":"[TEST TRANSLATION]"}}`)}}, ".")
	if err != nil {
		t.Fatal(err)
	}

	handler := withLanguages(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeError(w, service.ErrSparkPrune) }), registry.Negotiate)

	for tag, want := range map[string]string{"en": "[NEW WORDING]", "qaa": "[TEST TRANSLATION]"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		req.Header.Set("Accept-Language", tag)

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		var body struct{ Code, Error string }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}

		if w.Code != http.StatusConflict || body.Code != "spark.prune" || body.Error != want || w.Header().Get("Content-Language") != tag {
			t.Fatal(w.Code, body, w.Header())
		}
	}
}
