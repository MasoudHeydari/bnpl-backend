package gin_test

import (
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"
)

// Typed checks supplement the all-source structural checks. Loading the
// packages in one operation per build profile reuses imports/type information
// instead of invoking go list for each Resource or file.
func checkTypedRESTResource(pkg *packages.Package) []restViolation {
	var violations []restViolation
	info, fset := pkg.TypesInfo, pkg.Fset
	typeDefs := map[types.Object]*ast.TypeSpec{}
	functions := map[types.Object]*ast.FuncDecl{}
	for _, file := range pkg.Syntax {
		for _, declaration := range file.Decls {
			switch d := declaration.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						typeDefs[info.Defs[ts.Name]] = ts
					}
				}
			case *ast.FuncDecl:
				functions[info.Defs[d.Name]] = d
			}
		}
	}

	commandTypes := map[*types.Named]bool{}
	for _, file := range pkg.Syntax {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn := calledFunc(call, info)
			if fn == nil || fn.Pkg() == nil || !strings.Contains(fn.Pkg().Path(), "/pkg/core/usecase/") {
				return true
			}
			sig, ok := fn.Type().(*types.Signature)
			if !ok {
				return true
			}
			for i := 0; i < sig.Params().Len(); i++ {
				record := namedRecord(sig.Params().At(i).Type())
				if record == nil || record.Obj().Pkg() == nil || !strings.Contains(record.Obj().Pkg().Path(), "/pkg/core/usecase/") {
					continue
				}
				fields := record.Underlying().(*types.Struct)
				data := true
				for j := 0; j < fields.NumFields(); j++ {
					switch fields.Field(j).Type().Underlying().(type) {
					case *types.Interface, *types.Signature:
						data = false
					}
				}
				// A data-bearing argument is an input. An interface/function dependency
				// bundle (e.g. PointEligibilityRepositories) is orchestration wiring.
				if data {
					commandTypes[record] = true
				}
			}
			return true
		})
	}
	isInput := func(t types.Type) bool { return useCaseInput(t) || commandTypes[namedRecord(t)] }

	dto := func(t types.Type) bool {
		n := namedRecord(t)
		if n == nil || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != pkg.PkgPath {
			return false
		}
		st, _ := n.Underlying().(*types.Struct)
		name := strings.ToLower(n.Obj().Name())
		if strings.HasSuffix(name, "request") || strings.HasSuffix(name, "response") {
			return true
		}
		for i := 0; i < st.NumFields(); i++ {
			if transportTag(st.Tag(i)) {
				return true
			}
		}
		return false
	}

	var bindingCore func(types.Type, map[types.Type]bool) bool
	bindingCore = func(t types.Type, seen map[types.Type]bool) bool {
		if t == nil || seen[t] {
			return false
		}
		seen[t] = true
		switch v := types.Unalias(t).(type) {
		case *types.Pointer:
			return bindingCore(v.Elem(), seen)
		case *types.Slice:
			return bindingCore(v.Elem(), seen)
		case *types.Array:
			return bindingCore(v.Elem(), seen)
		case *types.Named:
			if _, ok := v.Underlying().(*types.Struct); !ok {
				return false
			}
			if v.Obj().Pkg() != nil && coreTypePath(v.Obj().Pkg().Path()) {
				return true
			}
			// A local defined type (not merely an alias) whose RHS names a Core
			// entity still binds that entity's representation.
			if spec := typeDefs[v.Obj()]; spec != nil {
				if _, ok := spec.Type.(*ast.StructType); !ok && bindingCore(info.TypeOf(spec.Type), seen) {
					return true
				}
			}
			return bindingCore(v.Underlying(), seen)
		case *types.Struct:
			for i := 0; i < v.NumFields(); i++ {
				// Embedded records project all their fields into the HTTP shape. Named
				// scalar fields and explicit, separately shaped transport fields are fine.
				if v.Field(i).Embedded() && bindingCore(v.Field(i).Type(), seen) {
					return true
				}
			}
		}
		return false
	}

	for _, file := range pkg.Syntax {
		if ast.IsGenerated(file) {
			continue
		}
		name := filepath.Base(fset.Position(file.Pos()).Filename)
		for _, declaration := range file.Decls {
			d, ok := declaration.(*ast.FuncDecl)
			if !ok || d.Body == nil {
				continue
			}
			add := func(n ast.Node, rule, remedy string) {
				violations = append(violations, restViolation{fset.Position(n.Pos()), d.Name.Name, rule, remedy})
			}
			if name != "serdser.go" && d.Type.Results != nil {
				for _, field := range d.Type.Results.List {
					typ := info.TypeOf(field.Type)
					if dto(typ) || isInput(typ) {
						add(d, "transport mapper outside serdser.go", "move typed transport transform to serdser.go")
						break
					}
				}
			}
			if name != "error.go" && d.Type.Results != nil && d.Type.Results.NumFields() == 1 {
				typ := info.TypeOf(d.Type.Results.List[0].Type)
				if typ != nil && types.Identical(typ, types.Universe.Lookup("error").Type()) {
					for _, stmt := range d.Body.List {
						ret, ok := stmt.(*ast.ReturnStmt)
						if !ok || len(ret.Results) != 1 {
							continue
						}
						call, ok := ret.Results[0].(*ast.CallExpr)
						if !ok {
							continue
						}
						fn := calledFunc(call, info)
						if fn != nil && fn.Pkg() != nil && (strings.HasSuffix(fn.Pkg().Path(), "/pkg/core/cerr") || fn.Pkg().Path() == "fmt" && fn.Name() == "Errorf") {
							add(ret, "resource error constructor outside error.go", "move dedicated error constructor to error.go")
						}
					}
				}
			}
			for _, target := range typedBindingTargets(d, info, functions) {
				if bindingCore(info.TypeOf(target), map[types.Type]bool{}) {
					add(target, "direct binding to Core", "bind a separate transport DTO and map explicitly")
				}
			}
			ast.Inspect(d.Body, func(node ast.Node) bool {
				switch x := node.(type) {
				case *ast.CompositeLit:
					if name == "serdser.go" {
						break
					}
					typ := info.TypeOf(x)
					if dto(typ) {
						add(x, "inline transport DTO construction", "construct request/response data in serdser.go")
					} else if isInput(typ) {
						add(x, "inline UseCase input construction", "map the input in serdser.go")
					}
				case *ast.ValueSpec:
					if name != "serdser.go" && x.Type != nil && dto(info.TypeOf(x.Type)) {
						add(x, "inline transport DTO construction", "declare and bind transport data in serdser.go")
					}
				case *ast.CallExpr:
					if name != "serdser.go" {
						if id, ok := x.Fun.(*ast.Ident); ok {
							if builtin, ok := info.Uses[id].(*types.Builtin); ok && builtin.Name() == "new" && len(x.Args) == 1 {
								typ := info.TypeOf(x.Args[0])
								if dto(typ) {
									add(x, "inline transport DTO construction", "construct request/response data in serdser.go")
								}
								if isInput(typ) {
									add(x, "inline UseCase input construction", "map the input in serdser.go")
								}
							}
						}
					}
					callee := calledFunc(x, info)
					if callee == nil || callee.Pkg() == nil {
						break
					}
					path := callee.Pkg().Path()
					if name != "error.go" && strings.HasSuffix(path, "/pkg/core/cerr") && (callee.Name() == "NewPublic" || callee.Name() == "NewPublicWithParams") {
						add(x, "resource error constructor outside error.go", "move the specialized public error construction to error.go")
					}
					if path == "github.com/gin-gonic/gin" && len(x.Args) >= 2 && !registrationFile(name) {
						switch callee.Name() {
						case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "Any", "Handle":
							add(x, "route registration outside resource", "move to resource.go or build-specific resource file")
						}
					}
					if name == "serdser.go" {
						signature, _ := callee.Type().(*types.Signature)
						if signature != nil && signature.Recv() != nil && namedRecord(signature.Recv().Type()) != nil && (strings.Contains(path, "/pkg/core/usecase/") ||
							strings.HasSuffix(path, "/pkg/core/repo") ||
							strings.Contains(path, "/pkg/core/external/")) {
							add(x, "business dependency call in serdser.go", "keep use case orchestration in the handler or scoped flow helper")
						}
					}
				}
				return true
			})
		}
	}
	return violations
}

func transportTag(tag string) bool {
	for _, key := range []string{"json:", "form:", "uri:", "header:", "binding:"} {
		if strings.Contains(tag, key) {
			return true
		}
	}
	return false
}

func namedRecord(t types.Type) *types.Named {
	if t == nil {
		return nil
	}
	switch v := types.Unalias(t).(type) {
	case *types.Pointer:
		return namedRecord(v.Elem())
	case *types.Slice:
		return namedRecord(v.Elem())
	case *types.Array:
		return namedRecord(v.Elem())
	case *types.Named:
		if _, ok := v.Underlying().(*types.Struct); ok {
			return v
		}
	}
	return nil
}

func coreTypePath(path string) bool {
	return strings.Contains(path, "/pkg/core/usecase/") || strings.HasSuffix(path, "/pkg/core/model") ||
		strings.HasSuffix(path, "/pkg/core/repo") || strings.Contains(path, "/pkg/core/external/") || strings.Contains(path, "/gen/proto/")
}

func useCaseInput(t types.Type) bool {
	n := namedRecord(t)
	if n == nil || n.Obj().Pkg() == nil {
		return false
	}
	return strings.Contains(n.Obj().Pkg().Path(), "/pkg/core/usecase/") && strings.HasSuffix(n.Obj().Name(), "Input")
}

func calledFunc(call *ast.CallExpr, info *types.Info) *types.Func {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		fn, _ := info.Uses[fun].(*types.Func)
		return fn
	case *ast.SelectorExpr:
		fn, _ := info.Uses[fun.Sel].(*types.Func)
		return fn
	}
	return nil
}

func receiverIs(fn *types.Func, path, name string) bool {
	if fn == nil {
		return false
	}
	signature, ok := fn.Type().(*types.Signature)
	if !ok || signature.Recv() == nil {
		return false
	}
	t := namedRecord(signature.Recv().Type())
	return t != nil && t.Obj().Pkg() != nil && t.Obj().Pkg().Path() == path && t.Obj().Name() == name
}

// requestDerived follows local assignments, addresses, calls and selectors
// to an actual HTTP Request.Body or Gin GetRawData. Reading an unrelated JSON
// record inside an endpoint is not itself binding.
func requestDerived(expr ast.Expr, owner *ast.FuncDecl, info *types.Info) bool {
	initializers := map[types.Object][]ast.Expr{}
	ast.Inspect(owner.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok || (len(n.Lhs) != len(n.Rhs) && len(n.Rhs) != 1) {
					continue
				}
				obj := info.Defs[id]
				if obj == nil {
					obj = info.Uses[id]
				}
				rhs := n.Rhs[0]
				if len(n.Rhs) > 1 {
					rhs = n.Rhs[i]
				}
				initializers[obj] = append(initializers[obj], rhs)
			}
		case *ast.ValueSpec:
			for i, id := range n.Names {
				if len(n.Names) == len(n.Values) {
					initializers[info.Defs[id]] = append(initializers[info.Defs[id]], n.Values[i])
				}
			}
		}
		return true
	})
	seen := map[types.Object]bool{}
	var derived func(ast.Expr) bool
	derived = func(e ast.Expr) bool {
		found := false
		ast.Inspect(e, func(node ast.Node) bool {
			if found {
				return false
			}
			switch n := node.(type) {
			case *ast.SelectorExpr:
				typ := namedRecord(info.TypeOf(n.X))
				if n.Sel.Name == "Body" && typ != nil && typ.Obj().Pkg() != nil && typ.Obj().Pkg().Path() == "net/http" && typ.Obj().Name() == "Request" {
					found = true
				}
			case *ast.CallExpr:
				fn := calledFunc(n, info)
				if receiverIs(fn, "github.com/gin-gonic/gin", "Context") && fn.Name() == "GetRawData" {
					found = true
				}
			case *ast.Ident:
				obj := info.Uses[n]
				if obj != nil && !seen[obj] {
					seen[obj] = true
					for _, init := range initializers[obj] {
						if derived(init) {
							found = true
							break
						}
					}
				}
			}
			return !found
		})
		return found
	}
	return derived(expr)
}

// Request binding is determined by the resolved call's declaring package and
// receiver, not by a coincidental method name or an import alias.
func typedBindingTargets(d *ast.FuncDecl, info *types.Info, functions map[types.Object]*ast.FuncDecl) []ast.Expr {
	var targets []ast.Expr
	var targetIndex func(*ast.CallExpr, *ast.FuncDecl, map[*types.Func]bool) int
	targetIndex = func(call *ast.CallExpr, owner *ast.FuncDecl, traversed map[*types.Func]bool) int {
		fn := calledFunc(call, info)
		if fn == nil || fn.Pkg() == nil {
			return -1
		}
		name, path := fn.Name(), fn.Pkg().Path()
		if receiverIs(fn, "github.com/gin-gonic/gin", "Context") {
			switch name {
			case "Bind", "BindJSON", "BindQuery", "BindUri", "BindHeader", "ShouldBind", "ShouldBindJSON", "ShouldBindQuery", "ShouldBindUri", "ShouldBindHeader", "ShouldBindWith", "ShouldBindBodyWith", "MustBindWith":
				return 0
			}
		}
		if strings.HasSuffix(path, "/pkg/adapter/restful/gin/serdser") {
			switch name {
			case "Bind", "DecodeStrictJSON":
				return 1
			}
		}
		// Existing-domain evidence decoding is not HTTP request binding. Decode/
		// Unmarshal are checked only from a request-context function or local input
		// helper. This is intentionally bounded, not whole-program taint analysis.
		if path == "encoding/json" && name == "Unmarshal" && len(call.Args) > 0 && requestDerived(call.Args[0], owner, info) {
			return 1
		}
		if receiverIs(fn, "encoding/json", "Decoder") && name == "Decode" {
			if selector, ok := call.Fun.(*ast.SelectorExpr); ok && requestDerived(selector.X, owner, info) {
				return 0
			}
		}

		helper := functions[fn]
		if helper == nil || helper.Body == nil || traversed[fn] {
			return -1
		}
		traversed[fn] = true
		defer delete(traversed, fn)
		typedFn, _ := fn.Type().(*types.Signature)
		if typedFn == nil {
			return -1
		}
		// Inspect one helper chain for a forwarded parameter; does not execute it.
		result := -1
		ast.Inspect(helper.Body, func(n ast.Node) bool {
			inner, ok := n.(*ast.CallExpr)
			if !ok || result >= 0 {
				return result < 0
			}
			i := targetIndex(inner, helper, traversed)
			if i < 0 || i >= len(inner.Args) {
				return true
			}
			id, ok := inner.Args[i].(*ast.Ident)
			if !ok {
				return true
			}
			obj := info.Uses[id]
			for j := 0; j < typedFn.Params().Len(); j++ {
				if obj == typedFn.Params().At(j) {
					result = j
					break
				}
			}
			return result < 0
		})
		return result
	}
	ast.Inspect(d.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		i := targetIndex(call, d, map[*types.Func]bool{})
		if i >= 0 && i < len(call.Args) {
			targets = append(targets, call.Args[i])
		}
		return true
	})
	return targets
}

func architectureEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GOPROXY=") && !strings.HasPrefix(item, "GOSUMDB=") {
			env = append(env, item)
		}
	}
	return env
}

func loadTypedRESTProfile(profile string) ([]*packages.Package, error) {
	// Existing project modules must already be in the local module cache;
	// an architecture test must never download dependencies.
	cfg := &packages.Config{
		Mode:       packages.NeedName | packages.NeedCompiledGoFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		BuildFlags: []string{"-tags=go_json nomsgpack " + profile},
		Env:        append(architectureEnv(), "GOPROXY=off", "GOSUMDB=off"),
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("%s profile: %s", profile, p.Errors[0])
		}
	}
	return pkgs, nil
}
