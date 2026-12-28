package postgres

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

const (
	rowMapperPackage = "github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	pgxMapperPackage = "github.com/jackc/pgx/v5"
)

// Only these APIs use pgx's struct scanner. RowTo and RowToAddrOf are
// deliberately not included: they also support scalar SQL results.
func isStructRowMapper(path, name string) bool {
	switch path {
	case rowMapperPackage:
		switch name {
		case "QueryOne", "QueryAll", "ValueInto", "ValuesInto":
			return true
		}
	case pgxMapperPackage:
		switch name {
		case "RowToStructByName", "RowToStructByNameLax", "RowToStructByPos",
			"RowToAddrOfStructByName", "RowToAddrOfStructByNameLax", "RowToAddrOfStructByPos":
			return true
		}
	}

	return false
}

// A named type, alias or anonymous struct is valid as long as its actual
// underlying kind is struct. In particular a named UUID is still an array.
// A formal type parameter is a forwarding site, not a concrete row shape:
// the four existing internal generic forwards are checked at concrete caller
// sites. This check is not a whole-program generic data-flow or SQL parser.
func incompatibleRowMapperType(obj types.Object, instance types.Instance) bool {
	if obj == nil || obj.Pkg() == nil || !isStructRowMapper(obj.Pkg().Path(), obj.Name()) || instance.TypeArgs.Len() == 0 {
		return false
	}

	row := types.Unalias(instance.TypeArgs.At(0))
	if _, forward := row.(*types.TypeParam); forward {
		return false
	}

	_, isStruct := row.Underlying().(*types.Struct)
	return !isStruct
}

func incompatibleRowMappers(fset *token.FileSet, info *types.Info) []string {
	var diagnostics []string

	for id, instance := range info.Instances {
		obj := info.Uses[id]
		if !incompatibleRowMapperType(obj, instance) {
			continue
		}

		diagnostics = append(diagnostics, fmt.Sprintf(
			"%s: %s[%s] requires a struct row; use a row struct or a scalar Scan",
			fset.Position(id.Pos()),
			obj.Name(),
			instance.TypeArgs.At(0),
		))
	}

	sort.Strings(diagnostics)
	return diagnostics
}

// Parse eligible source files across the checkout to discover candidate
// packages without a static package list. The AST prefilter only saves type
// loading work; actual diagnostics use resolved Go symbols and types.
func rowMapperCandidates(root string, tags []string) ([]string, error) {
	ctx := build.Default
	ctx.BuildTags = tags
	dirs := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_") || entry.Name() == "vendor" || entry.Name() == "testdata" || entry.Name() == "graphify-out") {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}

		dir := filepath.Dir(path)
		if dirs[dir] {
			return nil
		}

		matched, err := ctx.MatchFile(dir, entry.Name())
		if err != nil || !matched {
			return err
		}

		tree, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}

		paths := make(map[string]bool)
		if dir == filepath.Join(root, "pkg", "adapter", "db", "postgres") {
			paths[rowMapperPackage] = true
		}

		for _, spec := range tree.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}

			if importPath == rowMapperPackage || importPath == pgxMapperPackage {
				paths[importPath] = true
			}
		}

		if len(paths) == 0 {
			return nil
		}

		ast.Inspect(tree, func(node ast.Node) bool {
			id, ok := node.(*ast.Ident)
			if ok {
				for importPath := range paths {
					if isStructRowMapper(importPath, id.Name) {
						dirs[dir] = true
						return false
					}
				}
			}

			return !dirs[dir]
		})

		return nil
	})
	if err != nil {
		return nil, err
	}

	patterns := make([]string, 0, len(dirs))
	for dir := range dirs {
		relative, err := filepath.Rel(root, dir)
		if err != nil {
			return nil, err
		}

		patterns = append(patterns, "./"+filepath.ToSlash(relative))
	}

	sort.Strings(patterns)
	return patterns, nil
}

func TestPostgresStructRowMapperArchitecture(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))

	profiles := map[string][]string{
		"development": {"go_json", "nomsgpack", "development", "integration", "e2e"},
		"production":  {"go_json", "nomsgpack", "production", "integration"},
	}

	for _, profile := range []string{"development", "production"} {
		t.Run(profile, func(t *testing.T) {
			tags := profiles[profile]
			patterns, err := rowMapperCandidates(root, tags)
			require.NoError(t, err)
			require.NotEmpty(t, patterns)

			loaded, err := packages.Load(&packages.Config{
				Dir:        root,
				Mode:       packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
				Tests:      true,
				BuildFlags: []string{"-tags=" + strings.Join(tags, " ")},
				Env:        append(os.Environ(), "GOPROXY=off", "GOSUMDB=off"),
			}, patterns...)
			require.NoError(t, err)
			require.NotEmpty(t, loaded)

			diagnostics := make(map[string]bool)
			for _, pkg := range loaded {
				require.Empty(t, pkg.Errors, pkg.ID)
				require.NotNil(t, pkg.TypesInfo, pkg.ID)
				for _, diagnostic := range incompatibleRowMappers(pkg.Fset, pkg.TypesInfo) {
					diagnostics[diagnostic] = true
				}
			}

			messages := make([]string, 0, len(diagnostics))
			for diagnostic := range diagnostics {
				messages = append(messages, diagnostic)
			}

			sort.Strings(messages)
			require.Empty(t, messages, strings.Join(messages, "\n"))
		})
	}
}

// Fixtures deliberately use real go/types instantiation rather than matching
// text: named arrays/scalars, aliases, pointers, and aliased pgx calls are
// rejected, while row structs, generic forwards and scalar-capable RowTo
// remain valid. The fixture signatures model only the relevant type parameter.
type rowMapperFixtureImporter map[string]*types.Package

func (i rowMapperFixtureImporter) Import(path string) (*types.Package, error) {
	if pkg, ok := i[path]; ok {
		return pkg, nil
	}

	return nil, fmt.Errorf("unexpected fixture import %s", path)
}

func TestPostgresStructRowMapperArchitectureFixtures(t *testing.T) {
	fset := token.NewFileSet()
	fixtures := rowMapperFixtureImporter{}
	for path, src := range map[string]string{
		rowMapperPackage: `package postgres; func QueryOne[T any]() T { var t T; return t }; func QueryAll[T any]() []T { return nil }`,
		pgxMapperPackage: `package pgx; func RowToStructByName[T any]() T { var t T; return t }; func RowToAddrOfStructByPos[T any]() *T { return nil }; func RowTo[T any]() T { var t T; return t }`,
	} {
		tree, err := parser.ParseFile(fset, "mapper.go", src, 0)
		require.NoError(t, err)
		pkg, err := new(types.Config).Check(path, fset, []*ast.File{tree}, nil)
		require.NoError(t, err)
		fixtures[path] = pkg
	}

	src := `package fixture
import db "` + rowMapperPackage + `"
import p "` + pgxMapperPackage + `"
type UUID [16]byte
type UUIDAlias = UUID
type Count int64
type Name string
type Row struct{ ID UUID }
type RowAlias = Row
func forwarding[T any]() T { return db.QueryOne[T]() }
func valid() {
    _ = db.QueryOne[Row]()
    _ = db.QueryAll[RowAlias]()
    _ = p.RowToStructByName[struct{ Value string }]()
    _ = p.RowToAddrOfStructByPos[Row]()
    _ = p.RowTo[UUID]()
}
func invalid() {
    _ = db.QueryOne[UUID]()
    _ = db.QueryOne[UUIDAlias]()
    _ = db.QueryOne[Count]()
    _ = db.QueryOne[Name]()
    _ = db.QueryOne[bool]()
    _ = db.QueryAll[[]Row]()
    _ = p.RowToStructByName[*Row]()
    _ = p.RowToAddrOfStructByPos[string]()
}
`
	tree, err := parser.ParseFile(fset, "fixture.go", src, 0)
	require.NoError(t, err)
	info := &types.Info{Uses: make(map[*ast.Ident]types.Object), Instances: make(map[*ast.Ident]types.Instance)}
	_, err = (&types.Config{Importer: fixtures}).Check("fixture", fset, []*ast.File{tree}, info)
	require.NoError(t, err)

	diagnostics := incompatibleRowMappers(fset, info)
	require.Len(t, diagnostics, 8)
	for _, expected := range []string{
		"QueryOne[fixture.UUID]", "QueryOne[fixture.UUIDAlias]", "QueryOne[fixture.Count]", "QueryOne[fixture.Name]",
		"QueryOne[bool]", "QueryAll[[]fixture.Row]", "RowToStructByName[*fixture.Row]", "RowToAddrOfStructByPos[string]",
	} {
		require.Contains(t, strings.Join(diagnostics, "\n"), expected)
	}
}
