package gin_test

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/packages"
)

const fixtureCore = "github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
const fixtureGin = "github.com/gin-gonic/gin"
const fixtureModel = "github.com/parstis/bnpl-backend/pkg/core/model"
const fixtureSerdser = "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
const fixtureCerr = "github.com/parstis/bnpl-backend/pkg/core/cerr"

type fixtureImporter struct {
	local map[string]*types.Package
	std   types.Importer
}

func (i fixtureImporter) Import(path string) (*types.Package, error) {
	if p := i.local[path]; p != nil {
		return p, nil
	}
	return i.std.Import(path)
}

func newFixtureImporter(t *testing.T) fixtureImporter {
	t.Helper()
	imp := fixtureImporter{local: map[string]*types.Package{}, std: importer.Default()}
	sources := []struct{ path, src string }{
		{fixtureGin, `package gin
import "net/http"
type Context struct {Request *http.Request}
type HandlerFunc func(*Context)
type RouterGroup struct{}
func (*RouterGroup) POST(string,...HandlerFunc) {}
func (*RouterGroup) GET(string,...HandlerFunc) {}
func (*Context) GetRawData() ([]byte,error) { return nil,nil }
func (*Context) JSON(int,any) {}
`},
		{fixtureCore, `package checkoutsessionuc
type ConfirmInput struct { Value string }
type ConfirmOutput struct { Value string }
type UseCase struct{}
func (*UseCase) Confirm(ConfirmInput) ConfirmOutput { return ConfirmOutput{} }
type SealDraft struct{Value string}
func (*UseCase) Seal(SealDraft) ConfirmOutput { return ConfirmOutput{} }
`},
		{fixtureModel, `package model
type ContractID string
type Contract struct { ID ContractID }
type Status string
type ScalarValue struct { value string }
func (*ScalarValue) UnmarshalText([]byte) error {return nil}
type SigningScope struct { Version int; MinimumSigners int }
func (*SigningScope) UnmarshalJSON([]byte) error {return nil}
type EntityWithCodec struct { ID ContractID }
func (*EntityWithCodec) UnmarshalJSON([]byte) error {return nil}
`},
		{"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/otherrs", "package otherrs"},
		{"github.com/parstis/bnpl-backend/pkg/core/repo", "package repo; type Command struct{ID string}"},
		{"github.com/parstis/bnpl-backend/pkg/core/external/fictional", "package fictional; type Command struct{ID string}"},
		{"github.com/parstis/bnpl-backend/gen/proto/fictional", "package fictional; type Command struct{ID string}"},
		{"github.com/google/uuid", "package uuid; type UUID [16]byte"},
		{fixtureCerr, `package cerr
type Details struct{}
func NewPublic(string,string,error,Details) error { return nil }
func InvalidArgument(error) error { return nil }
`},
		{fixtureSerdser, `package serdser
import ("github.com/gin-gonic/gin";"io")
func Bind(*gin.Context,any,...any) bool { return true }
func DecodeStrictJSON(io.Reader,any)(bool,error){return false,nil}
`},
	}
	for _, src := range sources {
		fs := token.NewFileSet()
		if src.path == fixtureGin {
			for _, method := range []string{"Bind", "BindJSON", "BindQuery", "BindUri", "BindHeader", "ShouldBind", "ShouldBindJSON", "ShouldBindQuery", "ShouldBindUri", "ShouldBindHeader", "ShouldBindWith", "ShouldBindBodyWith", "MustBindWith"} {
				src.src += "\nfunc (*Context) " + method + "(any,...any) error {return nil}\n"
			}
		}
		f, err := parser.ParseFile(fs, "stub.go", src.src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		conf := types.Config{Importer: imp}
		p, err := conf.Check(src.path, fs, []*ast.File{f}, nil)
		if err != nil {
			t.Fatalf("valid fixture dependency: %v", err)
		}
		imp.local[src.path] = p
	}
	return imp
}

func checkTypedFixture(t *testing.T, imp fixtureImporter, sources map[string]string) []restViolation {
	t.Helper()
	dir := t.TempDir()
	fs := token.NewFileSet()
	var files []*ast.File
	for name, src := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fs, path, src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	conf := types.Config{Importer: imp}
	pkg, err := conf.Check("example.com/pkg/adapter/restful/gin/samplers", fs, files, info)
	if err != nil {
		t.Fatalf("fixture is not valid Go: %v", err)
	}
	violations := checkTypedRESTResource(&packages.Package{PkgPath: pkg.Path(), Types: pkg, TypesInfo: info, Fset: fs, Syntax: files})
	// Structural tests also apply to these valid, type-checked fixtures.
	structural, err := checkRESTResource(dir)
	if err != nil {
		t.Fatal(err)
	}
	return append(violations, structural...)
}

func runTypedRESTFixtures(t *testing.T) {
	imp := newFixtureImporter(t)
	head := "package samplers\n"
	imports := fmt.Sprintf("import (g %q; uc %q)\n", fixtureGin, fixtureCore)
	coreBind := func(stmt string) map[string]string {
		return map[string]string{"create.go": head + imports + "func create(c *g.Context){" + stmt + "}"}
	}
	dtoFile := head + "type createResponse struct{Data string}; type innerResponse struct{Data string}; type createRequest struct{Data string}"
	cases := []struct {
		name  string
		files map[string]string
		rule  string
	}{
		{"two registered handlers", map[string]string{"create.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func create(c *g.Context){};func update(c *g.Context){}", "resource.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func Register(r *g.RouterGroup){r.POST(\"/a\",create);r.POST(\"/b\",update)}"}, "multiple endpoint handlers"},
		{"handler inside resource", map[string]string{"resource.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func Register(r *g.RouterGroup){r.POST(\"/a\",create)};func create(c *g.Context){}"}, "handler in resource registration"},
		{"bad handler filename", map[string]string{"wrong.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func create(c *g.Context){}", "resource.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func Register(r *g.RouterGroup){r.POST(\"/a\",create)}"}, "handler file name"},
		{"DTO in handler file", map[string]string{"create.go": head + "type createRequest struct{Value string}"}, "transport DTO outside standard file"},
		{"cross resource dependency", map[string]string{"helper.go": head + "import _ \"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/otherrs\""}, "cross-resource dependency"},
		{"production route registration", map[string]string{"create.go": "//go:build production\n\n" + head + fmt.Sprintf("import g %q\n", fixtureGin) + "func register(r *g.RouterGroup){r.POST(\"/a\",create)};func create(c *g.Context){}"}, "route registration outside resource"},
		{"dev route registration", map[string]string{"create.go": "//go:build development\n\n" + head + fmt.Sprintf("import g %q\n", fixtureGin) + "func register(r *g.RouterGroup){r.POST(\"/a\",create)};func create(c *g.Context){}"}, "route registration outside resource"},
		{"valid middleware and registration", map[string]string{"resource.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func Register(r *g.RouterGroup){r.GET(\"/a\",middleware(),get)}", "get.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func get(c *g.Context){}", "middleware.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func middleware()g.HandlerFunc{return func(*g.Context){}}", "swagger_schema.go": head + "type getEnvelope struct{Data string}"}, ""},

		{"typed mapper without name convention", map[string]string{"create.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "func arbitrary(v uc.ConfirmOutput) createResponse{return createResponse{Data:v.Value}}", "serdser.go": dtoFile}, "transport mapper outside serdser.go"},
		{"financingPlanFromContract", map[string]string{"create.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "func financingPlanFromContract(v uc.ConfirmOutput) createResponse{return createResponse{Data:v.Value}}", "serdser.go": dtoFile}, "transport mapper outside serdser.go"},
		{"buildCreateResponse", map[string]string{"create.go": head + "func buildCreateResponse(v string) createResponse{return createResponse{v}}", "serdser.go": dtoFile}, "transport mapper outside serdser.go"},
		{"convertOutput", map[string]string{"helper.go": head + "func convertOutput(v string) createResponse{return createResponse{v}}", "serdser.go": dtoFile}, "transport mapper outside serdser.go"},
		{"inline nested response", map[string]string{"create.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func create(c *g.Context){c.JSON(200,wrappedResponse{Nested:innerResponse{Data:\"x\"}})}", "serdser.go": dtoFile + "; type wrappedResponse struct{Nested innerResponse}"}, "inline transport DTO construction"},
		{"inline input", map[string]string{"create.go": head + imports + "func create(c *g.Context){var u uc.UseCase; u.Confirm(uc.ConfirmInput{Value:\"x\"})}"}, "inline UseCase input construction"},
		{"input without Input suffix", map[string]string{"create.go": head + imports + "func create(c *g.Context){var u uc.UseCase; u.Seal(uc.SealDraft{Value:\"x\"})}"}, "inline UseCase input construction"},
		{"direct var", coreBind("var in uc.ConfirmInput; c.ShouldBindJSON(&in)"), "direct binding to Core"},
		{"new pointer", coreBind("in:=new(uc.ConfirmInput); c.ShouldBindJSON(in)"), "direct binding to Core"},
		{"literal pointer", coreBind("in:=&uc.ConfirmInput{}; c.ShouldBindJSON(in)"), "direct binding to Core"},
		{"literal value", coreBind("in:=uc.ConfirmInput{}; c.ShouldBindJSON(&in)"), "direct binding to Core"},
		{"local alias", coreBind("type alias=uc.ConfirmInput; var in alias; c.ShouldBindJSON(&in)"), "direct binding to Core"},
		{"new at call", coreBind("c.ShouldBindJSON(new(uc.ConfirmInput))"), "direct binding to Core"},
		{"indirect pointer", coreBind("var in uc.ConfirmInput; target:=&in; c.ShouldBindJSON(target)"), "direct binding to Core"},
		{"declared pointer", coreBind("var in *uc.ConfirmInput; c.ShouldBindJSON(in)"), "direct binding to Core"},
		{"cross file alias", map[string]string{"create.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func create(c *g.Context){var in alias; c.ShouldBindJSON(&in)}", "serdser.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "type alias=uc.ConfirmInput"}, "direct binding to Core"},
		{"embedded core record", map[string]string{"create.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func create(c *g.Context){var in wrappedRequest;c.ShouldBindJSON(&in)}", "serdser.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "type wrappedRequest struct{uc.ConfirmInput}"}, "direct binding to Core"},
		{"binding helper", map[string]string{"create.go": head + imports + "func create(c *g.Context){var in uc.ConfirmInput; bind(c,&in)}", "serdser.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func bind(c *g.Context,target any){c.ShouldBindJSON(target)}"}, "direct binding to Core"},
		{"shared decoder", map[string]string{"create.go": head + fmt.Sprintf("import (g %q;uc %q;s %q)\n", fixtureGin, fixtureCore, fixtureSerdser) + "func create(c *g.Context){var in uc.ConfirmInput;s.DecodeStrictJSON(c.Request.Body,&in)}"}, "direct binding to Core"},
		{"HTTP json decoder", map[string]string{"create.go": head + fmt.Sprintf("import (g %q;uc %q;\"encoding/json\")\n", fixtureGin, fixtureCore) + "func create(c *g.Context){var in uc.ConfirmInput;d:=json.NewDecoder(c.Request.Body);d.Decode(&in)}"}, "direct binding to Core"},
		{"HTTP json unmarshal", map[string]string{"create.go": head + fmt.Sprintf("import (g %q;uc %q;\"encoding/json\")\n", fixtureGin, fixtureCore) + "func create(c *g.Context){var in uc.ConfirmInput;b,_:=c.GetRawData();json.Unmarshal(b,&in)}"}, "direct binding to Core"},
		{"specific error in handler", map[string]string{"create.go": head + fmt.Sprintf("import (e %q;g %q)\n", fixtureCerr, fixtureGin) + "func create(c *g.Context){_ = e.NewPublic(\"bad\",\"message\",nil,e.Details{})}"}, "resource error constructor outside error.go"},
		{"specific error in serdser", map[string]string{"serdser.go": head + fmt.Sprintf("import e %q\n", fixtureCerr) + "func errBad()error{return e.NewPublic(\"bad\",\"message\",nil,e.Details{})}"}, "resource error constructor outside error.go"},
		{"business call in mapper", map[string]string{"serdser.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "func toInput(u *uc.UseCase,in uc.ConfirmInput) uc.ConfirmOutput{return u.Confirm(in)}"}, "business dependency call in serdser.go"},
		{"development tagged mapper", map[string]string{"create.go": "//go:build development\n\n" + head + "func arbitrary(v string) createResponse{return createResponse{v}}", "serdser.go": dtoFile}, "transport mapper outside serdser.go"},
		{"production tagged mapper", map[string]string{"create.go": "//go:build production\n\n" + head + "func arbitrary(v string) createResponse{return createResponse{v}}", "serdser.go": dtoFile}, "transport mapper outside serdser.go"},
		{"valid projection and handler", nil, ""},
		{"non-HTTP JSON evidence", map[string]string{"evidence.go": head + fmt.Sprintf("import (g %q;uc %q;\"encoding/json\")\n", fixtureGin, fixtureCore) + "func evidence(c *g.Context,b []byte){var in uc.ConfirmInput;json.Unmarshal(b,&in)}"}, ""},
		{"unrelated method", map[string]string{"helper.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "type client struct{};func(client) Bind(any) {} ;func helper(c client){var in uc.ConfirmInput;c.Bind(&in)}"}, ""},
		{"valid named scalar DTO", map[string]string{"serdser.go": head + fmt.Sprintf("import (g %q;m %q)\n", fixtureGin, fixtureModel) + "type createRequest struct{ID m.ContractID};func parse(c *g.Context){var req createRequest;c.ShouldBindJSON(&req)}"}, ""},
		{"valid resource error", map[string]string{"error.go": head + fmt.Sprintf("import e %q\n", fixtureCerr) + "func errBad()error{return e.NewPublic(\"bad\",\"message\",nil,e.Details{})}"}, ""},
	}
	for _, tc := range []struct{ name, stmt string }{
		{"explicit var input", "var in uc.ConfirmInput;in.Value=\"x\";var u uc.UseCase;u.Confirm(in)"},
		{"explicit initializer input", "var in uc.ConfirmInput=uc.ConfirmInput{};var u uc.UseCase;u.Confirm(in)"},
		{"pointer var input", "var in *uc.ConfirmInput;in.Value=\"x\";var u uc.UseCase;u.Confirm(*in)"},
		{"local alias var input", "type localInput=uc.ConfirmInput;var in localInput;var u uc.UseCase;u.Confirm(in)"},
		{"multiple var input", "var first,second uc.ConfirmInput;var u uc.UseCase;u.Confirm(first);u.Confirm(second)"},
		{"grouped var input", "var (in uc.ConfirmInput);var u uc.UseCase;u.Confirm(in)"},
		{"signature var input", "var in uc.SealDraft;var u uc.UseCase;u.Seal(in)"},
	} {
		cases = append(cases, struct {
			name  string
			files map[string]string
			rule  string
		}{tc.name, coreBind(tc.stmt), "inline UseCase input construction"})
	}
	for _, tc := range []struct{ name, field string }{
		{"nested named", "Payload uc.ConfirmInput"},
		{"nested pointer", "Payload *uc.ConfirmInput"},
		{"nested slice", "Items []uc.ConfirmInput"},
		{"nested slice pointer", "Items []*uc.ConfirmInput"},
		{"nested array", "Items [2]uc.ConfirmInput"},
		{"nested map", "Items map[string]uc.ConfirmInput"},
		{"nested map pointer", "Items map[string]*uc.ConfirmInput"},
		{"nested anonymous", "Payload struct{ Value uc.ConfirmInput }"},
		{"nested multilevel", "Payload map[string][]*[2]struct{ Value uc.ConfirmInput }"},
		{"nested generic", "Payload wrapper[uc.ConfirmInput]"},
		{"nested alias", "Payload localAlias"},
		{"nested defined", "Payload localDefined"},
		{"nested recursive with core", "Next *createRequest; Payload uc.ConfirmInput"},
	} {
		files := map[string]string{"serdser.go": head + imports + "type wrapper[T any] struct{Value T};type localAlias=uc.ConfirmInput;type localDefined uc.ConfirmInput;type createRequest struct{" + tc.field + "};func parse(c *g.Context){var in createRequest;c.ShouldBindJSON(&in)}"}
		cases = append(cases, struct {
			name  string
			files map[string]string
			rule  string
		}{tc.name, files, "direct binding to Core"})
	}

	addCase := func(name string, files map[string]string, rule string) {
		cases = append(cases, struct {
			name  string
			files map[string]string
			rule  string
		}{name, files, rule})
	}
	mapper := head + fmt.Sprintf("import uc %q\n", fixtureCore) + "func toInput()(uc.ConfirmInput,bool){var in uc.ConfirmInput;in.Value=\"x\";return in,true}"
	addCase("valid var in mapper", map[string]string{"serdser.go": mapper}, "")
	for _, tc := range []struct{ name, body string }{
		{"valid inferred mapper holder", "in,ok:=toInput();if !ok{return};var u uc.UseCase;u.Confirm(in)"},
		{"valid declared mapper holder", "var in uc.ConfirmInput;var ok bool;in,ok=toInput();if !ok{return};var u uc.UseCase;u.Confirm(in)"},
		{"valid output var", "var out uc.ConfirmOutput;_ = out"},
		{"valid unrelated temp", "var in uc.ConfirmInput;_ = in"},
	} {
		files := coreBind(tc.body)
		files["serdser.go"] = mapper
		addCase(tc.name, files, "")
	}
	for _, tc := range []struct{ name, pkg, field string }{
		{"named core entity", fixtureModel, "m.Contract"},
		{"repo DTO", "github.com/parstis/bnpl-backend/pkg/core/repo", "m.Command"},
		{"external DTO", "github.com/parstis/bnpl-backend/pkg/core/external/fictional", "m.Command"},
		{"generated proto", "github.com/parstis/bnpl-backend/gen/proto/fictional", "m.Command"},
		{"entity custom JSON codec", fixtureModel, "m.EntityWithCodec"},
	} {
		addCase(tc.name, map[string]string{"serdser.go": head + fmt.Sprintf("import (g %q;m %q)\n", fixtureGin, tc.pkg) + "type createRequest struct{Payload *" + tc.field + "};func parse(c *g.Context){var in createRequest;c.ShouldBindJSON(&in)}"}, "direct binding to Core")
	}
	for _, tc := range []struct{ name, fields, binder, rule string }{
		{"JSON ignored core", "Payload m.Contract `json:\"-\"`", "ShouldBindJSON", ""},
		{"JSON ignored but query binds", "Payload m.Contract `json:\"-\" form:\"payload\"`", "ShouldBindQuery", "direct binding to Core"},
		{"form ignored core", "Payload m.Contract `form:\"-\"`", "ShouldBindQuery", ""},
		{"header ignored core", "Payload m.Contract `header:\"-\"`", "ShouldBindHeader", ""},
		{"URI ignored core", "Payload m.Contract `uri:\"-\"`", "ShouldBindUri", ""},
		{"unknown binder ignores no global fields", "Payload m.Contract `json:\"-\"`", "ShouldBind", "direct binding to Core"},
		{"unexported core field", "hidden m.Contract", "ShouldBindJSON", ""},
		{"valid scalar codec", "Payload m.ScalarValue", "ShouldBindJSON", ""},
		{"valid signing scope JSON codec", "Payload m.SigningScope", "ShouldBindJSON", ""},
		{"signing scope query", "Payload m.SigningScope", "ShouldBindQuery", "direct binding to Core"},
		{"signing scope header", "Payload m.SigningScope", "ShouldBindHeader", "direct binding to Core"},
		{"signing scope URI", "Payload m.SigningScope", "ShouldBindUri", "direct binding to Core"},
		{"valid enum", "Payload m.Status", "ShouldBindJSON", ""},
	} {
		addCase(tc.name, map[string]string{"serdser.go": head + fmt.Sprintf("import (g %q;m %q)\n", fixtureGin, fixtureModel) + "type createRequest struct{" + tc.fields + "};func parse(c *g.Context){var in createRequest;c." + tc.binder + "(&in)}"}, tc.rule)
	}
	addCase("local defined Core record", map[string]string{"serdser.go": head + imports + "func parse(c *g.Context){type localDefined uc.ConfirmInput; type inner struct{Data localDefined};var in inner;c.ShouldBindJSON(&in)}"}, "direct binding to Core")
	files := coreBind("var in uc.ConfirmInput;in,_=toInput();in.Value=\"changed\";var u uc.UseCase;u.Confirm(in)")
	files["serdser.go"] = mapper
	addCase("var holder mutated after mapper", files, "inline UseCase input construction")

	files = coreBind("var in uc.ConfirmInput=completeInput();in.Value=\"changed\";var u uc.UseCase;u.Confirm(in)")
	files["serdser.go"] = mapper + ";func completeInput()uc.ConfirmInput{in,_:=toInput();return in}"
	addCase("initialized var holder mutated after mapper", files, "inline UseCase input construction")
	files = coreBind("var in uc.ConfirmInput=completeInput();var u uc.UseCase;u.Confirm(in)")
	files["serdser.go"] = mapper + ";func completeInput()uc.ConfirmInput{in,_:=toInput();return in}"
	addCase("valid initialized var mapper holder", files, "")

	addCase("valid recursive and nested transport containers", map[string]string{"serdser.go": head + fmt.Sprintf("import(g %q;u %q;\"time\";\"encoding/json\")\n", fixtureGin, "github.com/google/uuid") + "type nestedRequest struct{Next *nestedRequest; ID u.UUID;Timestamp time.Time;Raw json.RawMessage};type createRequest struct{Payload map[string][]*nestedRequest};func parse(c *g.Context){var in createRequest;c.ShouldBindJSON(&in)}"}, "")
	addCase("valid output-only core projection", map[string]string{"serdser.go": head + fmt.Sprintf("import m %q\n", fixtureModel) + "type createResponse struct{Payload m.Contract};func output(v m.Contract)createResponse{return createResponse{v}}"}, "")

	for _, method := range []string{"Bind", "BindJSON", "BindQuery", "BindUri", "BindHeader", "ShouldBind", "ShouldBindQuery", "ShouldBindUri", "ShouldBindHeader", "ShouldBindWith", "ShouldBindBodyWith", "MustBindWith"} {
		cases = append(cases, struct {
			name  string
			files map[string]string
			rule  string
		}{method, coreBind("in:=new(uc.ConfirmInput);c." + method + "(in)"), "direct binding to Core"})
	}
	for _, tc := range cases {
		if tc.name == "valid projection and handler" {
			tc.files = map[string]string{"serdser.go": head + fmt.Sprintf("import uc %q\n", fixtureCore) + "type createResponse struct{Data string};func toCreateResponse(v uc.ConfirmOutput)createResponse{return createResponse{v.Value}}", "create.go": head + imports + "func create(c *g.Context){c.JSON(200,toCreateResponse(uc.ConfirmOutput{}))}", "resource.go": head + fmt.Sprintf("import g %q\n", fixtureGin) + "func Register(r *g.RouterGroup){r.POST(\"/\",create);r.POST(\"/alias\",create)}"}
		}
		t.Run(tc.name, func(t *testing.T) {
			violations := checkTypedFixture(t, imp, tc.files)
			if tc.rule == "" {
				if len(violations) > 0 {
					t.Fatalf("unexpected: %v", violations)
				}
				return
			}
			matches := 0
			for _, v := range violations {
				if v.rule == tc.rule {
					matches++
				}
			}
			if matches == 0 {
				t.Fatalf("missing %s: %v", tc.rule, violations)
			}
			if tc.rule == "inline UseCase input construction" && matches != 1 {
				t.Fatalf("duplicate %s diagnostics: %v", tc.rule, violations)
			}
		})
	}
}
