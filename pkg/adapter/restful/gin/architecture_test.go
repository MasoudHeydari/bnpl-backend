package gin_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

type restViolation struct {
	position          token.Position
	symbol, rule, fix string
}

func (v restViolation) String() string {
	return fmt.Sprintf("%s: %s: %s; %s", v.position, v.symbol, v.rule, v.fix)
}

// Scan source independently of build tags so disabled handlers cannot escape checks.
func checkRESTResource(dir string) ([]restViolation, error) {
	const op = "gin_test.checkRESTResource"
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: list source: %w", op, err)
	}

	files := map[string]*ast.File{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("%s: parse source: %w", op, err)
		}

		if !ast.IsGenerated(file) {
			files[name] = file
		}
	}

	registered := map[string]bool{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isRegistrationCall(call) {
				return true
			}
			last := call.Args[len(call.Args)-1]
			if factory, ok := last.(*ast.CallExpr); ok {
				last = factory.Fun
			}
			if name := expressionName(last); name != "" {
				registered[name] = true
			}
			return true
		})
	}

	var violations []restViolation
	for name, f := range files {
		add := func(node ast.Node, symbol, rule, fix string) {
			violations = append(violations, restViolation{fset.Position(node.Pos()), symbol, rule, fix})
		}
		imports := map[string]string{}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			alias := filepath.Base(path)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			imports[alias] = path
			if strings.Contains(path, "/pkg/adapter/restful/gin/") && strings.HasSuffix(path, "rs") && filepath.Base(path) != f.Name.Name {
				add(imp, path, "cross-resource dependency", "extract shared transport contract")
			}
			if strings.Contains(path, "/pkg/adapter/db/") || strings.Contains(path, "/pkg/adapter/infrastructure/messaging/") || strings.Contains(path, "/pkg/adapter/external/") {
				add(imp, path, "infrastructure dependency", "wire a Core use case instead")
			}
		}
		handlers := 0
		for _, declaration := range f.Decls {
			switch d := declaration.(type) {
			case *ast.FuncDecl:
				if registrationFile(name) && !strings.HasPrefix(d.Name.Name, "Register") && !strings.HasPrefix(d.Name.Name, "register") && !strings.HasPrefix(d.Name.Name, "New") {
					add(d, d.Name.Name, "non-wiring function in resource", "move non-registration code to its responsibility file")
				}
				if name == "swagger_schema.go" {
					add(d, d.Name.Name, "function in Swagger schema file", "keep Swagger schema file documentation-only")
				}
				if isEndpoint(d, registered) {
					handlers++
					if registrationFile(name) {
						add(d, d.Name.Name, "handler in resource registration", "move to a separate handler file")
					}
					if want := restSnakeCase(d.Name.Name) + ".go"; name != want {
						add(d, d.Name.Name, "handler file name", "use "+want)
					}
				}

				if d.Body != nil {
					ast.Inspect(d.Body, func(n ast.Node) bool {
						if call, ok := n.(*ast.CallExpr); ok && isRegistrationCall(call) && !registrationFile(name) {
							add(call, d.Name.Name, "route registration outside resource", "move to resource.go or build-specific resource file")
						}

						if st, ok := n.(*ast.StructType); ok && transportStruct("", st) {
							add(st, d.Name.Name, "anonymous transport DTO", "define a named DTO in serdser.go")
						}

						if literal, ok := n.(*ast.CompositeLit); ok {
							if selector, ok := literal.Type.(*ast.SelectorExpr); ok && selector.Sel.Name == "H" {
								if alias, ok := selector.X.(*ast.Ident); ok && imports[alias.Name] == "github.com/gin-gonic/gin" {
									add(literal, d.Name.Name, "anonymous Gin response", "define a named response DTO")
								}
							}
						}

						return true
					})
					for _, binding := range directCoreBindings(d, imports) {
						add(binding, d.Name.Name, "direct binding to Core", "define transport DTO and map explicitly")
					}
				}
				if transportMapper(d.Name.Name) && name != "serdser.go" {
					add(d, d.Name.Name, "transport mapper outside serdser.go", "move mapper to serdser.go")
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if ok && transportStruct(ts.Name.Name, st) && name != "serdser.go" && name != "swagger_schema.go" {
						add(ts, ts.Name.Name, "transport DTO outside standard file", "move to serdser.go (Swagger-only schemas to swagger_schema.go)")
					}
					if (strings.HasSuffix(ts.Name.Name, "Envelope") || strings.HasSuffix(ts.Name.Name, "SuccessSchema")) && name != "swagger_schema.go" {
						add(ts, ts.Name.Name, "Swagger envelope outside schema file", "move documentation-only envelope to swagger_schema.go")
					}
				}
			}
		}
		if handlers > 1 {
			add(f, f.Name.Name, "multiple endpoint handlers", "put each handler in a separate file")
		}
	}
	sort.Slice(violations, func(i, j int) bool { return violations[i].String() < violations[j].String() })

	return violations, nil
}

func registrationFile(name string) bool {
	return name == "resource.go" || name == "resource_development.go" || name == "resource_production.go"
}
func expressionName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}
func isRegistrationCall(c *ast.CallExpr) bool {
	s, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || len(c.Args) < 2 || !isGinRouter(s.X) {
		return false
	}
	switch s.Sel.Name {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "Any", "Handle":
		return true
	}
	return false
}

// A registration is a Gin router call, not every unrelated method named GET.
func isGinRouter(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		if x.Obj == nil {
			return false
		}
		switch d := x.Obj.Decl.(type) {
		case *ast.Field:
			return isRouterType(d.Type)
		case *ast.ValueSpec:
			if d.Type != nil && isRouterType(d.Type) {
				return true
			}
			for _, v := range d.Values {
				if isGinRouter(v) {
					return true
				}
			}
		case *ast.AssignStmt:
			for _, v := range d.Rhs {
				if isGinRouter(v) {
					return true
				}
			}
		}
	case *ast.CallExpr:
		if selector, ok := x.Fun.(*ast.SelectorExpr); ok {
			if selector.Sel.Name == "Group" {
				return isGinRouter(selector.X)
			}
			if ident, ok := selector.X.(*ast.Ident); ok && ident.Name == "gin" && (selector.Sel.Name == "New" || selector.Sel.Name == "Default") {
				return true
			}
		}
	}
	return false
}

func isRouterType(e ast.Expr) bool {
	if pointer, ok := e.(*ast.StarExpr); ok {
		e = pointer.X
	}
	if selector, ok := e.(*ast.SelectorExpr); ok {
		switch selector.Sel.Name {
		case "IRouter", "RouterGroup", "Engine":
			return true
		}
	}
	return false
}

func isEndpoint(d *ast.FuncDecl, registered map[string]bool) bool {
	if d.Doc != nil && strings.Contains(d.Doc.Text(), "@Router") {
		return true
	}
	if !registered[d.Name.Name] {
		return false
	}
	if d.Type.Results != nil && len(d.Type.Results.List) == 1 {
		if s, ok := d.Type.Results.List[0].Type.(*ast.SelectorExpr); ok && s.Sel.Name == "HandlerFunc" {
			return true
		}
	}
	if d.Type.Results != nil || d.Type.Params.NumFields() != 1 {
		return false
	}
	p, ok := d.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	s, ok := p.X.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Context"
}
func restSnakeCase(name string) string {
	r := []rune(name)
	var b strings.Builder
	for i, c := range r {
		if i > 0 && unicode.IsUpper(c) && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || i+1 < len(r) && unicode.IsLower(r[i+1])) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(c))
	}
	return b.String()
}
func transportStruct(name string, st *ast.StructType) bool {
	if strings.HasSuffix(name, "Request") || strings.HasSuffix(name, "Response") {
		return true
	}
	for _, f := range st.Fields.List {
		if f.Tag != nil {
			for _, tag := range []string{"json:", "form:", "uri:", "header:", "binding:"} {
				if strings.Contains(f.Tag.Value, tag) {
					return true
				}
			}
		}
	}
	return false
}
func transportMapper(name string) bool {
	for _, prefix := range []string{"to", "project", "Project"} {
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix) && unicode.IsUpper(rune(name[len(prefix)])) {
			return true
		}
	}
	return false
}
func directCoreBindings(d *ast.FuncDecl, imports map[string]string) []ast.Node {
	var coreType func(ast.Expr) bool
	seen := map[*ast.TypeSpec]bool{}
	coreType = func(expr ast.Expr) bool {
		core := false
		ast.Inspect(expr, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if ident, ok := x.X.(*ast.Ident); ok {
					p := imports[ident.Name]
					core = core || strings.Contains(p, "/pkg/core/usecase/") || strings.HasSuffix(p, "/pkg/core/model") || strings.HasSuffix(p, "/pkg/core/repo") || strings.Contains(p, "/pkg/core/external/") || strings.Contains(p, "/gen/proto/")
				}
			case *ast.Ident:
				if x.Obj != nil {
					if spec, ok := x.Obj.Decl.(*ast.TypeSpec); ok && !seen[spec] {
						seen[spec] = true
						if _, isStruct := spec.Type.(*ast.StructType); !isStruct {
							core = core || coreType(spec.Type)
						}
						delete(seen, spec)
					}
				}
			}
			return !core
		})
		return core
	}
	var bindings []ast.Node
	ast.Inspect(d.Body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := expressionName(c.Fun)
		// JSON projection of existing domain evidence is not request binding.
		// Direct Unmarshal is considered input when the function receives a
		// Gin context or request; streaming Decode and bind helpers are checked.
		if name == "Unmarshal" && !acceptsHTTPRequest(d) {
			return true
		}
		switch name {
		case "Bind", "bind", "bindRuleJSON", "ShouldBind", "ShouldBindJSON", "ShouldBindWith", "BindJSON", "Decode", "Unmarshal", "DecodeStrictJSON":
			for _, arg := range c.Args {
				if call, ok := arg.(*ast.CallExpr); ok && expressionName(call.Fun) == "new" && len(call.Args) == 1 {
					if coreType(call.Args[0]) {
						bindings = append(bindings, arg)
					}
					continue
				}

				u, ok := arg.(*ast.UnaryExpr)
				if !ok || u.Op != token.AND {
					continue
				}
				switch x := u.X.(type) {
				case *ast.Ident:
					if x.Obj == nil {
						continue
					}
					switch decl := x.Obj.Decl.(type) {
					case *ast.ValueSpec:
						if decl.Type != nil && coreType(decl.Type) {
							bindings = append(bindings, arg)
						}
					case *ast.AssignStmt:
						for _, rhs := range decl.Rhs {
							if literal, ok := rhs.(*ast.CompositeLit); ok && coreType(literal.Type) {
								bindings = append(bindings, arg)
							}
						}
					}
				case *ast.CompositeLit:
					if coreType(x.Type) {
						bindings = append(bindings, arg)
					}
				}
			}
		}
		return true
	})
	return bindings
}

func acceptsHTTPRequest(d *ast.FuncDecl) bool {
	for _, field := range d.Type.Params.List {
		if pointer, ok := field.Type.(*ast.StarExpr); ok {
			if selector, ok := pointer.X.(*ast.SelectorExpr); ok && (selector.Sel.Name == "Context" || selector.Sel.Name == "Request") {
				return true
			}
		}
	}
	return false
}

func TestRESTArchitectureFixtures(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"valid", map[string]string{"create.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\n// @Router /items [post]\nfunc create(c *gin.Context) {}", "resource.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\nfunc Register(r *gin.RouterGroup){r.POST(\"/items\",create)}", "serdser.go": "package samplers\ntype createRequest struct { Name string }"}, ""},
		{"multiple", map[string]string{"create.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\n// @Router /a [post]\nfunc create(c *gin.Context) {}\n// @Router /b [post]\nfunc update(c *gin.Context) {}"}, "multiple endpoint handlers"},
		{"dto", map[string]string{"create.go": "package samplers\ntype createRequest struct { Name string }"}, "transport DTO outside standard file"},
		{"resource", map[string]string{"resource.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\n// @Router /a [post]\nfunc create(c *gin.Context) {}"}, "handler in resource registration"},
		{"name", map[string]string{"wrong.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\n// @Router /a [post]\nfunc create(c *gin.Context) {}"}, "handler file name"},
		{"cross-resource", map[string]string{"serdser.go": "package samplers\nimport \"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs\""}, "cross-resource dependency"},
		{"core-bind", map[string]string{"create.go": "package samplers\nimport \"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc\"\nfunc create(){ var in checkoutsessionuc.ConfirmInput; bind(nil,&in) }"}, "direct binding to Core"},
		{"unannotated-registered", map[string]string{"resource.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\nfunc Register(r *gin.RouterGroup){ group:=r.Group(\"/x\"); group.POST(\"/a\",create) }\nfunc create(c *gin.Context) {}"}, "handler in resource registration"},
		{"unrelated-method", map[string]string{"client.go": "package samplers\ntype client struct{}\nfunc (client) GET(a,b string){}\nfunc fetch(c client){c.GET(\"a\",\"b\")}"}, ""},
		{"swagger-envelope", map[string]string{"serdser.go": "package samplers\ntype itemSuccessSchema struct { Data string }"}, "Swagger envelope outside schema file"},
		{"core-alias-bind", map[string]string{"create.go": "package samplers\nimport \"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc\"\ntype aliasedInput = checkoutsessionuc.ConfirmInput\nfunc create(){var in aliasedInput;bind(nil,&in)}"}, "direct binding to Core"},
		{"core-new-bind", map[string]string{"create.go": "package samplers\nimport \"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc\"\nfunc create(){bind(nil,new(checkoutsessionuc.ConfirmInput))}"}, "direct binding to Core"},
		{"anonymous-gin-response", map[string]string{"create.go": "package samplers\nimport \"github.com/gin-gonic/gin\"\nfunc create(c *gin.Context){c.JSON(200,gin.H{\"ok\":true})}"}, "anonymous Gin response"},
		{"dev-registration", map[string]string{"create.go": "//go:build development\n\npackage samplers\nimport \"github.com/gin-gonic/gin\"\nfunc register(r *gin.RouterGroup){r.POST(\"/a\",create)}"}, "route registration outside resource"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, src := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
			}
			v, err := checkRESTResource(dir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(v) > 0 {
					t.Fatalf("unexpected: %v", v)
				}
				return
			}
			for _, x := range v {
				if x.rule == tc.want {
					return
				}
			}
			t.Fatalf("missing %q: %v", tc.want, v)
		})
	}
}

// TestRESTResourceArchitecture discovers current and future Resource packages.
func TestRESTResourceArchitecture(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasSuffix(entry.Name(), "rs") {
			continue
		}
		found++
		t.Run(entry.Name(), func(t *testing.T) {
			violations, err := checkRESTResource(entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range violations {
				t.Error(v.String())
			}
		})
	}
	if found == 0 {
		t.Fatal("no REST resources discovered")
	}
}
