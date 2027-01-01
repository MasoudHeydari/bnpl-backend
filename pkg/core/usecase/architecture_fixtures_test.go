package usecase_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

func countRule(vs []violation, rule string) int {
	n := 0
	for _, v := range vs {
		if strings.Contains(v.rule, rule) {
			n++
		}
	}
	return n
}

func TestUseCaseArchitectureSourceFixtures(t *testing.T) {
	cases := []struct {
		name, src string
		rules     map[string]int
	}{
		{"valid", `package sample
import "encoding/json"
import ce "github.com/parstis/bnpl-backend/pkg/core/cerr"
type Snapshot struct{ Payload json.RawMessage ` + "`json:\"payload\"`" + ` }
func diagnostic() error{return ce.Conflict(nil)}`, nil},
		{"bad", `package sample
import web "net/http"
import pg "github.com/jackc/pgx/v5"
import ce "github.com/parstis/bnpl-backend/pkg/core/cerr"
type Input struct{ Name string ` + "`json:\"name\" binding:\"required\" form:\"name\"`" + ` }
func broken()error{return ce.NewPublic(0,"",nil,ce.Details{})}`, map[string]int{"forbidden UseCase dependency": 2, "transport tag in UseCase": 2}},
		{"error.go", `package sample
import c "github.com/parstis/bnpl-backend/pkg/core/cerr"
func dedicated()error{return c.NewPublic(0,"",nil,c.Details{})}`, nil},
		{"sample.go", `// Package sample describes a fixture.
package sample
type Unexpected struct{}`, map[string]int{"package documentation file has declarations": 1}},
		{"sample.go", `package sample`, map[string]int{"package documentation missing godoc": 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			f, e := parser.ParseFile(fset, tc.name, tc.src, parser.ParseComments)
			if e != nil {
				t.Fatal(e)
			}
			vs := sourceViolations(fset, f, tc.name)
			total := 0
			for rule, n := range tc.rules {
				total += n
				if got := countRule(vs, rule); got != n {
					t.Errorf("%s: got %d want %d: %v", rule, got, n, vs)
				}
			}
			if len(vs) != total {
				t.Fatalf("unexpected diagnostics: %v", vs)
			}
		})
	}
}

// A real Go type-checker resolves method selection, aliases and named
// queryer types. Fixture packages are only in-process test declarations, not
// replacement types used when checking the production repository.
type fixtureImporter struct{ packages map[string]*types.Package }

func (f fixtureImporter) Import(path string) (*types.Package, error) {
	if p := f.packages[path]; p != nil {
		return p, nil
	}
	return importer.Default().Import(path)
}

func fixturePackage(t *testing.T, path, src string) *types.Package {
	t.Helper()
	fs := token.NewFileSet()
	f, e := parser.ParseFile(fs, "fixture.go", src, 0)
	if e != nil {
		t.Fatal(e)
	}
	p, e := (&types.Config{}).Check(path, fs, []*ast.File{f}, nil)
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestUseCaseArchitectureTypedFixtures(t *testing.T) {
	rp := fixturePackage(t, repoPath, `package repo
 type Tx interface{ Marker() }
 type Queryer interface{ Get() }
 type Repo interface{ Tx(Tx) Queryer }
 `)
	ce := fixturePackage(t, cerrPath, `package cerr
 type Details struct{}
 func Conflict(error,...any)error{return nil}
 func NewPublic(int,string,error,Details)error{return nil}
 `)
	pkg := usecasePath + "sampleuc"
	cases := []struct {
		name, src string
		rules     map[string]int
	}{
		{"create.go", `package sampleuc
 import rp "github.com/parstis/bnpl-backend/pkg/core/repo"
 type TxAlias = rp.Tx
 func (uc *UseCase) Create(tx TxAlias){q:=uc.repo.Tx(tx);q.Get()}
 `, nil}, // explicit Tx hook is technical; named binder remains checked
		{"create.go", `package sampleuc
 import rp "github.com/parstis/bnpl-backend/pkg/core/repo"
 func (uc *UseCase) Create(){var tx rp.Tx;q:=uc.repo.Tx(tx);q.Get()}
 `, nil},
		{"bad.go", `package sampleuc
 import r "github.com/parstis/bnpl-backend/pkg/core/repo"
 import ce "github.com/parstis/bnpl-backend/pkg/core/cerr"
 type QueryerAlias = r.Queryer
 func consume(QueryerAlias){}
 var badGlobal = (&UseCase{}).repo.Tx(nil)
 func (uc *UseCase) Create(){uc.repo.Tx(nil).Get();consume(uc.repo.Tx(nil));_ = struct{Q r.Queryer}{Q:uc.repo.Tx(nil)};uc.queryer=uc.repo.Tx(nil);_ = uc.repo.Tx(nil).(QueryerAlias);_ = ce.Conflict(nil,map[string]any{"internal":1})}
 type AliasDetails = ce.Details
 func publicErr()error{return ce.NewPublic(0,"",nil,AliasDetails{})}
 func (uc *UseCase) List(){}
 `, map[string]int{"repository queryer used inline": 6, "ignored legacy error map": 1, "independent operation file name": 2, "multiple independent UseCase operations": 1, "specialized public error outside error.go": 1, "structured error details outside error.go": 1}},
		{"error.go", `package sampleuc
 import ce "github.com/parstis/bnpl-backend/pkg/core/cerr"
 func publicErr()error{return ce.NewPublic(0,"",nil,ce.Details{})}
 `, nil},
		{"create.go", `package sampleuc
 import ce "github.com/parstis/bnpl-backend/pkg/core/cerr"
 type diagnostic struct{}
 func(diagnostic) NewPublic(){}
 func (uc *UseCase) Create(){_ = ce.Conflict(nil);ce:=diagnostic{};ce.NewPublic()}
 `, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := token.NewFileSet()
			wire, e := parser.ParseFile(fs, "usecase.go", `package sampleuc
import rp "github.com/parstis/bnpl-backend/pkg/core/repo"
type UseCase struct{repo rp.Repo; queryer rp.Queryer}
func New()*UseCase{return &UseCase{}}
`, 0)
			if e != nil {
				t.Fatal(e)
			}
			f, e := parser.ParseFile(fs, tc.name, tc.src, 0)
			if e != nil {
				t.Fatal(e)
			}
			info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
			_, e = (&types.Config{Importer: fixtureImporter{map[string]*types.Package{repoPath: rp, cerrPath: ce}}}).Check(pkg, fs, []*ast.File{wire, f}, info)
			if e != nil {
				t.Fatal(e)
			}
			vs := typeViolations(fs, f, info, pkg, tc.name)
			total := 0
			for rule, n := range tc.rules {
				total += n
				if got := countRule(vs, rule); got != n {
					t.Errorf("%s: got %d want %d: %v", rule, got, n, vs)
				}
			}
			if len(vs) != total {
				t.Fatalf("unexpected diagnostics: %v", vs)
			}
			if w := typeViolations(fs, wire, info, pkg, "usecase.go"); len(w) != 0 {
				t.Fatalf("valid constructor diagnostics: %v", w)
			}
		})
	}
}

func TestUseCaseArchitectureConstructorFixture(t *testing.T) {
	fs := token.NewFileSet()
	f, e := parser.ParseFile(fs, "operations.go", `package sampleuc
type UseCase struct{}
type Alias = UseCase
func New()*Alias{return &UseCase{}}
`, 0)
	if e != nil {
		t.Fatal(e)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	pkg := usecasePath + "sampleuc"
	_, e = (&types.Config{}).Check(pkg, fs, []*ast.File{f}, info)
	if e != nil {
		t.Fatal(e)
	}
	vs := typeViolations(fs, f, info, pkg, "operations.go")
	if len(vs) != 2 || countRule(vs, "UseCase declaration outside usecase.go") != 1 || countRule(vs, "UseCase constructor outside usecase.go") != 1 {
		t.Fatalf("unexpected diagnostics: %v", vs)
	}
}
