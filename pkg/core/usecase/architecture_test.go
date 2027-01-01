package usecase_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/tools/go/packages"
)

const (
	modulePath  = "github.com/parstis/bnpl-backend"
	repoPath    = modulePath + "/pkg/core/repo"
	cerrPath    = modulePath + "/pkg/core/cerr"
	usecasePath = modulePath + "/pkg/core/usecase/"
)

type violation struct {
	position             token.Position
	symbol, rule, remedy string
}

func (v violation) String() string {
	return fmt.Sprintf("%s: %s: %s; %s", v.position, v.symbol, v.rule, v.remedy)
}

func forbiddenUseCaseImport(path string) bool {
	for _, forbidden := range []string{
		"testing", "net/http", "github.com/stretchr/testify", "github.com/gin-gonic/gin",
		"github.com/jackc/pgx", "github.com/redis/go-redis", "github.com/segmentio/kafka-go",
		"github.com/twmb/franz-go", "github.com/IBM/sarama", "github.com/Shopify/sarama",
		"github.com/confluentinc/confluent-kafka-go", "github.com/go-redis/redis", "github.com/redis/rueidis",
		"google.golang.org/grpc", "google.golang.org/protobuf",
		modulePath + "/pkg/adapter", modulePath + "/gen", modulePath + "/pkg/core/mock", modulePath + "/test",
	} {
		if path == forbidden || strings.HasPrefix(path, forbidden+"/") {
			return true
		}
	}
	return false
}

func useCaseErrorFile(name string) bool {
	return name == "error.go" || name == "error_development.go" || name == "error_production.go"
}

// Source-level conventions apply to disabled build-profile files too. JSON
// tags are deliberately not banned: Core persists canonical commands, Saga
// state, snapshots and event/audit evidence. Transport annotations are distinct.
func sourceViolations(fset *token.FileSet, file *ast.File, name string) []violation {
	if ast.IsGenerated(file) {
		return nil
	}
	var out []violation
	add := func(n ast.Node, symbol, rule, remedy string) {
		out = append(out, violation{fset.Position(n.Pos()), symbol, rule, remedy})
	}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := filepath.Base(path)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if forbiddenUseCaseImport(path) {
			add(imp, path, "forbidden UseCase dependency", "inject a Core port or move test-only code to a test file/support package")
		}
		if (path == cerrPath || path == repoPath) && alias == "." {
			add(imp, path, "dot import hides architectural ownership", "use an explicit package import")
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Field:
			if x.Tag == nil {
				break
			}
			value, err := strconv.Unquote(x.Tag.Value)
			if err != nil {
				break
			}
			tags := reflect.StructTag(value)
			for _, key := range []string{"binding", "form", "query", "uri", "header", "swaggertype", "format", "enums", "example", "extensions", "swaggerignore"} {
				if _, ok := tags.Lookup(key); ok {
					field := "embedded field"
					if len(x.Names) > 0 {
						field = x.Names[0].Name
					}
					add(x, field, "transport tag in UseCase: "+key, "put HTTP validation/documentation on the REST DTO; preserve canonical JSON")
				}
			}

		}
		return true
	})
	if name == file.Name.Name+".go" {
		if len(file.Decls) != 0 {
			add(file, file.Name.Name, "package documentation file has declarations", "keep only package godoc and package clause")
		}
		if file.Doc == nil || !strings.HasPrefix(file.Doc.Text(), "Package "+file.Name.Name+" ") {
			add(file, file.Name.Name, "package documentation missing godoc", "document the package in its package-named file")
		}
	}
	return out
}

func namedType(t types.Type) *types.Named {
	if t == nil {
		return nil
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, _ := t.(*types.Named)
	return n
}

func namedAt(t types.Type, path, name string) bool {
	n := namedType(t)
	return n != nil && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path && n.Obj().Name() == name
}

func operationFile(name string) string {
	var out strings.Builder
	r := []rune(name)
	for i, c := range r {
		if i > 0 && unicode.IsUpper(c) && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || (unicode.IsUpper(r[i-1]) && i+1 < len(r) && unicode.IsLower(r[i+1]))) {
			out.WriteByte('_')
		}
		out.WriteRune(unicode.ToLower(c))
	}
	return out.String() + ".go"
}

// Only specific technical roles are exempt from the one independent operation
// per file rule: bootstrap-only setters/validation, explicit transaction-port
// adapters, and historically grouped phases/accessors with a documented role.
// A method named Validate with business inputs remains an independent operation.
func technicalMethod(pkg, name string, sig *types.Signature) bool {
	if strings.HasPrefix(name, "Validate") && sig.Params().Len() == 0 {
		return true
	}
	if strings.HasPrefix(name, "With") || strings.HasPrefix(name, "Set") {
		hasContext := false
		for i := 0; i < sig.Params().Len(); i++ {
			if namedAt(sig.Params().At(i).Type(), "context", "Context") {
				hasContext = true
			}
		}
		if !hasContext && (sig.Results().Len() == 0 || (sig.Results().Len() == 1 && namedAt(sig.Results().At(0).Type(), pkg, "UseCase"))) {
			return true
		}
	}
	for i := 0; i < sig.Params().Len(); i++ {
		p := sig.Params().At(i).Type()
		if namedAt(p, repoPath, "Tx") || namedAt(p, repoPath, "Conn") {
			return true
		}
	}
	switch strings.TrimPrefix(pkg, usecasePath) + "." + name {
	case "policymanagementuc.Registry", "otp.Terms", "merchantpaymentlinkuc.TrustedClientKey", "merchantpaymentlinkuc.UsePointIssuanceSources":
		return true // technical accessor, client-key derivation or wiring
	case "financialcorepaymentresultuc.ReassessSettledContract", "financialcorepaymentresultuc.ReassessSettledAttempt":
		return true // post-commit coordination hooks, not independent repayment operations
	case "repaymentbatchuc.RequireCustomerBatch":
		return true // shared ownership guard used by adapters before invoking a batch operation
	case "contractuc.PrepareCheckoutContract", "contractuc.SubmitPreparedCheckoutFulfillment":
		return true // two historical Saga phases of CreateContract; shared command and result
	}
	return false
}

func repositoryBinding(info *types.Info, call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Conn" && sel.Sel.Name != "Tx") || len(call.Args) != 1 {
		return false
	}
	method := info.Selections[sel]
	if method == nil {
		return false
	}
	sig, ok := method.Obj().Type().(*types.Signature)
	if !ok || sig.Results().Len() != 1 {
		return false
	}
	result := namedType(sig.Results().At(0).Type())
	if result == nil || result.Obj().Pkg() == nil || result.Obj().Pkg().Path() != repoPath {
		return false
	}
	_, isQueryer := result.Underlying().(*types.Interface)
	return isQueryer
}

func typeViolations(fset *token.FileSet, file *ast.File, info *types.Info, pkg string, name string) []violation {
	if ast.IsGenerated(file) {
		return nil
	}
	var out []violation
	add := func(n ast.Node, symbol, rule, remedy string) {
		out = append(out, violation{fset.Position(n.Pos()), symbol, rule, remedy})
	}
	count := 0
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if t, ok := spec.(*ast.TypeSpec); ok && t.Name.Name == "UseCase" && name != "usecase.go" {
					add(t, t.Name.Name, "UseCase declaration outside usecase.go", "place the primary UseCase and collaborators in usecase.go")
				}
			}
		case *ast.FuncDecl:
			obj, ok := info.Defs[d.Name].(*types.Func)
			if !ok {
				continue
			}
			sig := obj.Type().(*types.Signature)
			if sig.Recv() == nil {
				if d.Name.Name == "New" && sig.Results().Len() > 0 && namedAt(sig.Results().At(0).Type(), pkg, "UseCase") && name != "usecase.go" {
					add(d, d.Name.Name, "UseCase constructor outside usecase.go", "place the primary constructor in usecase.go")
				}
				continue
			}
			if !d.Name.IsExported() || !namedAt(sig.Recv().Type(), pkg, "UseCase") || technicalMethod(pkg, d.Name.Name, sig) {
				continue
			}
			count++
			if name != operationFile(d.Name.Name) {
				add(d, d.Name.Name, "independent operation file name", "move operation to "+operationFile(d.Name.Name))
			}
		}
	}
	if count > 1 {
		add(file, file.Name.Name, "multiple independent UseCase operations", "give each independent operation its own file")
	}
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok {
			if repositoryBinding(info, call) {
				// Only local variable binding is allowed. A selector, function
				// argument, type assertion or struct literal is not a named binder.
				i := len(stack) - 1
				for i >= 0 {
					if _, ok := stack[i].(*ast.ParenExpr); !ok {
						break
					}
					i--
				}
				bound := false
				local := func(id *ast.Ident) bool {
					obj := info.Defs[id]
					if obj == nil {
						obj = info.Uses[id]
					}
					v, ok := obj.(*types.Var)
					return ok && id.Name != "_" && v.Pkg() != nil && v.Parent() != v.Pkg().Scope() && !v.IsField()
				}
				if i >= 0 {
					// Match the exact RHS slot; a different local in a parallel
					// assignment cannot legitimize writing a queryer into a field.
					var arg ast.Node = call
					if i+1 < len(stack) {
						arg = stack[i+1]
					}
					switch p := stack[i].(type) {
					case *ast.AssignStmt:
						for j, rhs := range p.Rhs {
							if rhs == arg && j < len(p.Lhs) {
								if id, ok := p.Lhs[j].(*ast.Ident); ok {
									bound = local(id)
								}
							}
						}
					case *ast.ValueSpec:
						for j, rhs := range p.Values {
							if rhs == arg && j < len(p.Names) {
								bound = local(p.Names[j])
							}
						}
					}
				}
				if !bound {
					add(call, "Conn/Tx", "repository queryer used inline", "bind to a scoped XxxQ local before use, retaining evaluation and lock order")
				}
			}
			if s, ok := call.Fun.(*ast.SelectorExpr); ok {
				if obj := info.Uses[s.Sel]; obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == cerrPath {
					if s.Sel.Name == "NewPublic" || s.Sel.Name == "NewPublicWithParams" {
						if !useCaseErrorFile(name) {
							add(call, s.Sel.Name, "specialized public error outside error.go", "move the named constructor to error.go; keep Code, key, details, params and cause")
						}
					} else if f, ok := obj.(*types.Func); ok {
						sig := f.Type().(*types.Signature)
						if sig.Variadic() {
							for i, arg := range call.Args {
								if i < sig.Params().Len()-1 {
									continue
								}
								t := info.TypeOf(arg)
								if t != nil {
									if _, ok := types.Unalias(t).Underlying().(*types.Map); ok {
										add(arg, s.Sel.Name, "ignored legacy error map", "pass supported cerr.Details when public context is needed; do not silently pass arbitrary metadata")
									}
								}
							}
						}
					}
				}
			}
		}
		if lit, ok := n.(*ast.CompositeLit); ok && !useCaseErrorFile(name) {
			if typ := info.TypeOf(lit); typ != nil && (namedAt(typ, cerrPath, "Details") || namedAt(typ, cerrPath, "Violation")) {
				add(lit, namedType(typ).Obj().Name(), "structured error details outside error.go", "keep client-safe details in the named error constructor")
			}
		}
		stack = append(stack, n)
		return true
	})
	return out
}

func TestUseCaseArchitecture(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", "..", ".."))
	useRoot := filepath.Join(root, "pkg", "core", "usecase")
	fset := token.NewFileSet()
	var violations []violation
	packageNames := map[string]string{}
	documented := map[string]bool{}
	err := filepath.WalkDir(useRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != useRoot && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, e := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if e != nil {
			return e
		}
		if !ast.IsGenerated(f) {
			dir := filepath.Dir(path)
			packageNames[dir] = f.Name.Name
			if d.Name() == f.Name.Name+".go" {
				documented[dir] = true
			}
		}
		violations = append(violations, sourceViolations(fset, f, d.Name())...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, name := range packageNames {
		if !documented[dir] {
			violations = append(violations, violation{token.Position{Filename: filepath.Join(dir, name+".go"), Line: 1, Column: 1}, name, "package documentation file missing", "add package godoc in a doc-only package-named file"})
		}
	}
	for _, profile := range []string{"development", "production"} {
		cfg := &packages.Config{Dir: root, Env: append(os.Environ(), "GOPROXY=off", "GOSUMDB=off"), BuildFlags: []string{"-tags=go_json nomsgpack " + profile}, Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports}
		pkgs, e := packages.Load(cfg, "./pkg/core/usecase/...")
		if e != nil {
			t.Fatal(e)
		}
		if n := packages.PrintErrors(pkgs); n != 0 {
			t.Fatalf("%s: %d package load errors", profile, n)
		}
		for _, p := range pkgs {
			for _, f := range p.Syntax {
				name := filepath.Base(p.Fset.Position(f.Package).Filename)
				if strings.HasSuffix(name, "_test.go") {
					continue
				}
				violations = append(violations, typeViolations(p.Fset, f, p.TypesInfo, p.PkgPath, name)...)
			}
		}
	}
	sort.Slice(violations, func(i, j int) bool { return violations[i].String() < violations[j].String() })
	seen := map[string]bool{}
	for _, v := range violations {
		if !seen[v.String()] {
			t.Error(v.String())
			seen[v.String()] = true
		}
	}
}
