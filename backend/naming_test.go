package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestContractNaming(t *testing.T) {
	files := token.NewFileSet()

	for _, root := range []string{"internal/campfire", "internal/shared", "internal/spark"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}

			file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}

			for _, issue := range namingIssues(files, filepath.ToSlash(path), file) {
				t.Errorf("%s: %q: expected %s", files.Position(issue.pos), issue.name, issue.want)
			}

			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

const snakeWord = `[a-z][a-z0-9]*(_[a-z0-9]+)*`

var (
	snakeCase     = regexp.MustCompile(`^` + snakeWord + `$`)
	auditID       = regexp.MustCompile(`^` + snakeWord + `(\.` + snakeWord + `)+$`)
	pathSegment   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	pathParameter = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)
)

type namingIssue struct {
	pos  token.Pos
	name string
	want string
}

func stringLiteral(expr ast.Expr) string {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}

	value, _ := strconv.Unquote(lit.Value)

	return value
}

func ownedJSONName(path, name string) bool {
	switch path {
	case "internal/campfire/themes/builtins.go": // Theme manifests use camelCase.
		return false
	case "internal/campfire/service/egg.go", "internal/spark/runtime/crash_docker.go", "internal/spark/runtime/seccomp.go":
		return false // Upstream formats.
	case "internal/shared/model/ember_json.go":
		return name != "artUrl" && name != "updateUrl" // Legacy Ember and Spark wire compatibility.
	}

	return true
}

type nameChecks struct {
	issues     []namingIssue
	queryDecls map[token.Pos]bool
	uses       map[*ast.Ident]types.Object
}

func (c *nameChecks) check(expr ast.Expr, name string, pattern *regexp.Regexp, want string) {
	if !pattern.MatchString(name) {
		c.issues = append(c.issues, namingIssue{expr.Pos(), name, want})
	}
}

// Check literal declarations and reads, not strings in comments, fixtures,
// compatibility maps or arbitrary calls such as HTTP header lookups.
func namingIssues(files *token.FileSet, path string, file *ast.File) []namingIssue {
	var checks nameChecks

	for node := range ast.Preorder(file) {
		switch n := node.(type) {
		case *ast.AssignStmt:
			if file.Name.Name == "api" && n.Tok == token.DEFINE && len(n.Lhs) == len(n.Rhs) {
				for i, value := range n.Rhs {
					checks.bindQuery(files, file, n.Lhs[i], value)
				}
			}
		case *ast.ValueSpec:
			if file.Name.Name == "api" && len(n.Names) == len(n.Values) {
				for i, value := range n.Values {
					checks.bindQuery(files, file, n.Names[i], value)
				}
			}
		case *ast.Field:
			if n.Tag == nil {
				continue
			}

			tag := reflect.StructTag(stringLiteral(n.Tag))
			if name, _, _ := strings.Cut(tag.Get("json"), ","); name != "" && name != "-" && ownedJSONName(path, name) {
				checks.check(n.Tag, name, snakeCase, "snake_case JSON field")
			}
		case *ast.CallExpr:
			checks.call(file.Name.Name, n)
		case *ast.IndexExpr:
			if file.Name.Name == "api" && checks.isQuery(n.X) {
				checks.query(n.Index)
			}
		case *ast.CompositeLit:
			if typ, ok := n.Type.(*ast.SelectorExpr); ok && typ.Sel.Name == "AuditEvent" {
				for _, elt := range n.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok && isName(kv.Key, "Action") {
						checks.action(kv.Value)
					}
				}
			}
		}
	}

	return checks.issues
}

func isName(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)

	return ok && id.Name == name
}

func (c *nameChecks) call(pkg string, call *ast.CallExpr) {
	args := call.Args
	if len(args) == 0 {
		return
	}

	switch fn := call.Fun.(type) {
	case *ast.Ident:
		if pkg != "api" {
			return
		}

		switch {
		case fn.Name == "route" && len(args) >= 3:
			c.route(args[0])
			c.action(args[1])
		case (fn.Name == "server" || fn.Name == "platform") && len(args) >= 4:
			c.route(args[0])
			c.action(args[2])
		case fn.Name == "auditOperation" && len(args) == 2:
			c.action(args[1])
		case fn.Name == "writeJSON" && len(args) == 3:
			c.responseMap(args[2])
		}
	case *ast.SelectorExpr:
		switch fn.Sel.Name {
		case "Handle", "HandleFunc":
			if pkg == "api" {
				c.route(args[0])
			}
		case "Get", "Has":
			if pkg == "api" && c.isQuery(fn.X) {
				c.query(args[0])
			}
		case "callAudited":
			if pkg == "sftp" && len(args) == 3 {
				c.action(args[1])
			}
		case "ResourceAction", "Action":
			if !isName(fn.X, "audit") {
				return
			}

			for _, arg := range args {
				if fn.Sel.Name == "Action" || !snakeCase.MatchString(stringLiteral(arg)) {
					c.action(arg)
				}
			}
		}
	}
}

func (c *nameChecks) responseMap(expr ast.Expr) {
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return
	}

	if _, ok := lit.Type.(*ast.MapType); !ok {
		return
	}

	for _, elem := range lit.Elts {
		if pair, ok := elem.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.BasicLit); ok && key.Kind == token.STRING {
				c.check(key, stringLiteral(key), snakeCase, "snake_case JSON field")
			}
		}
	}
}

func (c *nameChecks) action(expr ast.Expr) {
	if action := stringLiteral(expr); action != "" {
		c.check(expr, action, auditID, "audit action in dot.separated_snake_case")
	}
}

func (c *nameChecks) route(expr ast.Expr) {
	route := stringLiteral(expr)
	if _, path, ok := strings.Cut(route, " "); ok {
		route = path
	}

	if !strings.HasPrefix(route, "/api/") {
		return
	}

	for segment := range strings.SplitSeq(route[1:], "/") {
		if param, ok := strings.CutPrefix(segment, "{"); ok && strings.HasSuffix(param, "}") {
			c.check(expr, strings.TrimSuffix(param, "}"), pathParameter, "camelCase path parameter")
		} else {
			c.check(expr, segment, pathSegment, "kebab-case path segment")
		}
	}
}

func (c *nameChecks) query(expr ast.Expr) {
	if name := stringLiteral(expr); name != "" {
		c.check(expr, name, snakeCase, "snake_case query parameter")
	}
}

// Resolve bindings only in files with direct query aliases. The isolated
// file lacks imports and sibling declarations, so type errors are expected.
func (c *nameChecks) bindQuery(files *token.FileSet, file *ast.File, name, value ast.Expr) {
	if !isURLQuery(value) {
		return
	}

	if c.queryDecls == nil {
		c.queryDecls = make(map[token.Pos]bool)
		c.uses = make(map[*ast.Ident]types.Object)
		config := types.Config{Error: func(error) {}}
		_, _ = config.Check(file.Name.Name, files, []*ast.File{file}, &types.Info{Uses: c.uses})
	}

	c.queryDecls[name.Pos()] = true
}

func (c *nameChecks) isQuery(expr ast.Expr) bool {
	if id, ok := expr.(*ast.Ident); ok {
		obj := c.uses[id]

		return obj != nil && c.queryDecls[obj.Pos()]
	}

	return isURLQuery(expr)
}

func isURLQuery(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}

	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Query" {
		return false
	}

	field, ok := fn.X.(*ast.SelectorExpr)

	return ok && field.Sel.Name == "URL"
}

func TestNamingBoundaries(t *testing.T) {
	const src = `package api
	type response struct {
		A string ` + "`json:\"server_id,omitempty\"`" + `
		B string ` + "`json:\"-\"`" + `
		C string ` + "`gorm:\"index\" json:\"serverId,omitempty\"`" + `
	}
	func register() {
		route("GET /api/v1/status-pages/{pageID}", "", handler)
		server("POST /api/v1/reset-2fa/{entryKey}", permission, "user.mfa.reset", handler)
		platform("POST /api/v1/check_update/{user_id}", permission, "plugin.check-update", handler)
		mux.HandleFunc("GET /api/v1/public/statusPages", handler)
		r.Header.Get("X-Request-ID")
		r.URL.Query().Get("server-id")
		_ = r.URL.Query()["pageSize"]
		auditOperation(r, "login")
		audit.ResourceAction("server.files", "read-chunk")
		_ = database.AuditEvent{Action: "statusPage.create"}
	}`

	checkNamingFixture(t, src, "serverId", "check_update", "user_id", "plugin.check-update", "statusPages", "server-id", "pageSize", "login", "read-chunk", "statusPage.create")
}

func TestNamingResponseMaps(t *testing.T) {
	const src = `package api
	func response() {
		writeJSON(w, 200, map[string]any{"serverId": id, "server_name": name, dynamic: val})
		writeJSON(w, 200, map[string]string{"next-page": cursor})
		writeJSON(w, 200, payload{ServerID: id})
		writeJSON(w, 200, map[string]any{"metadata": map[string]string{"Upstream-Key": val}})
		writeHeaders(w, 200, map[string]string{"X-Request-ID": id})
	}`

	checkNamingFixture(t, src, "serverId", "next-page")
}

func TestNamingQueryBindings(t *testing.T) {
	const src = `package api
	func handle() {
		params := r.URL.Query()
		params.Get("sparkId")
		if params := r.Header; params.Get("X-Request-ID") != "" {
			_ = params["X-Trace-ID"]
		}
		_ = params["status-page"]
		if values := r.URL.Query(); values.Has("pageSize") {
			values.Get("page_size")
		}
		var other = r.URL.Query()
		other.Get("userId")
	}
	func unrelated() {
		params := r.Header
		params.Get("X-Request-ID")
	}`

	checkNamingFixture(t, src, "sparkId", "status-page", "pageSize", "userId")
}

func checkNamingFixture(t *testing.T, src string, want ...string) {
	t.Helper()

	files := token.NewFileSet()

	file, err := parser.ParseFile(files, "fixture.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}

	issues := namingIssues(files, "fixture.go", file)
	got := make([]string, len(issues))

	for i, issue := range issues {
		got[i] = issue.name
	}

	if !slices.Equal(got, want) {
		t.Errorf("invalid names = %q, want %q", got, want)
	}
}
