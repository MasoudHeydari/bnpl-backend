package coverage

import (
	"bytes"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const module = "github.com/parstis/bnpl-backend/"

type generatorOptions struct {
	Dir        string `yaml:"dir"`
	Filename   string `yaml:"filename"`
	Structname string `yaml:"structname"`
}

type config struct {
	generatorOptions `yaml:",inline"`
	BuildTags        string `yaml:"build-tags"`
	Packages         map[string]struct {
		Config     generatorOptions `yaml:"config"`
		Interfaces map[string]struct {
			Config generatorOptions `yaml:"config"`
		} `yaml:"interfaces"`
	} `yaml:"packages"`
}

type interfaceKey struct {
	Package string
	Name    string
}

type declaredInterface struct {
	SourcePackageName string
	Methods           []string
}

// TestCoreMockeryCoverage is run by the normal unit and integration targets.
// Use make mock to refresh generated files; do not edit the mocks by hand.
func TestCoreMockeryCoverage(t *testing.T) {
	root := filepath.Clean("../../../..")
	devConfig := loadConfig(t, root, ".mockery.yaml")
	prodConfig := loadConfig(t, root, ".mockery.production.yaml")
	dev := scanInterfaces(t, root, devConfig.BuildTags)
	prod := scanInterfaces(t, root, prodConfig.BuildTags)
	variants := make(map[interfaceKey]declaredInterface)
	for key, production := range prod {
		development, ok := dev[key]
		if !ok || !slices.Equal(production.Methods, development.Methods) {
			variants[key] = production
		}
	}

	files := map[string]interfaceKey{}
	coveredDev := verifyConfig(t, root, devConfig, dev, files)
	coveredProd := verifyConfig(t, root, prodConfig, variants, files)

	err := filepath.WalkDir(filepath.Join(root, "pkg/core/mock"), func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "mock_") && strings.HasSuffix(entry.Name(), ".go") {
			relative, relErr := filepath.Rel(root, file)
			if relErr != nil {
				return relErr
			}

			if _, ok := files[relative]; !ok {
				t.Errorf("generated mock is not configured: %s", relative)
			}
		}

		return nil
	})
	require.NoError(t, err)
	t.Logf("%d Core interfaces and %d production-only variants match Mockery config and output", coveredDev, coveredProd)
}

func loadConfig(t *testing.T, root, filename string) config {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(root, filename))
	require.NoError(t, err)

	var cfg config
	require.NoError(t, yaml.Unmarshal(raw, &cfg))

	return cfg
}

func verifyConfig(
	t *testing.T,
	root string,
	cfg config,
	interfaces map[interfaceKey]declaredInterface,
	files map[string]interfaceKey,
) int {
	t.Helper()

	covered := 0
	for pkg, settings := range cfg.Packages {
		for name, item := range settings.Interfaces {
			key := interfaceKey{Package: pkg, Name: name}
			source := declaredInterface{SourcePackageName: path.Base(pkg)}
			if strings.HasPrefix(pkg, module+"pkg/core/") {
				iface, ok := interfaces[key]
				if !ok {
					t.Errorf("stale Mockery interface: %s.%s", pkg, name)
					continue
				}

				source = iface
				delete(interfaces, key)
				covered++
			}

			options := cfg.generatorOptions
			options.apply(settings.Config)
			options.apply(item.Config)
			data := map[string]string{"SrcPackageName": source.SourcePackageName, "InterfaceName": name}
			relative := filepath.Clean(filepath.Join(render(t, options.Dir, data), render(t, options.Filename, data)))
			if previous, ok := files[relative]; ok {
				t.Errorf("generated output %s is shared by %v and %v", relative, previous, key)
			}

			files[relative] = key
			verifyGenerated(t, filepath.Join(root, relative), render(t, options.Structname, data), source.Methods)
		}
	}

	for key := range interfaces {
		t.Errorf("Core interface is not configured for %s: %s.%s", cfg.BuildTags, key.Package, key.Name)
	}

	return covered
}

func scanInterfaces(t *testing.T, root, tags string) map[interfaceKey]declaredInterface {
	t.Helper()

	result := map[interfaceKey]declaredInterface{}
	ctx := build.Default
	ctx.BuildTags = strings.Split(tags, ",")
	err := filepath.WalkDir(filepath.Join(root, "pkg/core"), func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() {
			if file == filepath.Join(root, "pkg/core/mock") {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}

		matched, matchErr := ctx.MatchFile(filepath.Dir(file), filepath.Base(file))
		if matchErr != nil || !matched {
			return matchErr
		}

		relative, relErr := filepath.Rel(root, filepath.Dir(file))
		if relErr != nil {
			return relErr
		}

		node, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return parseErr
		}

		for _, decl := range node.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.TYPE {
				continue
			}

			for _, spec := range group.Specs {
				typ, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}

				iface, ok := typ.Type.(*ast.InterfaceType)
				if !ok {
					continue
				}

				key := interfaceKey{Package: module + filepath.ToSlash(relative), Name: typ.Name.Name}
				source := result[key]
				source.SourcePackageName = node.Name.Name
				for _, field := range iface.Methods.List {
					for _, name := range field.Names {
						source.Methods = append(source.Methods, name.Name)
					}
				}

				slices.Sort(source.Methods)
				result[key] = source
			}
		}

		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, result)

	return result
}

func (opts *generatorOptions) apply(next generatorOptions) {
	if next.Dir != "" {
		opts.Dir = next.Dir
	}

	if next.Filename != "" {
		opts.Filename = next.Filename
	}

	if next.Structname != "" {
		opts.Structname = next.Structname
	}
}

func render(t *testing.T, value string, data map[string]string) string {
	t.Helper()

	tmpl, err := template.New("mockery").Option("missingkey=error").Parse(value)
	require.NoError(t, err)

	var result bytes.Buffer
	require.NoError(t, tmpl.Execute(&result, data))

	return result.String()
}

func verifyGenerated(t *testing.T, file, structname string, methods []string) {
	t.Helper()

	raw, err := os.ReadFile(file)
	if !assertNoError(t, err) {
		return
	}

	if !bytes.HasPrefix(raw, []byte("// Code generated by mockery; DO NOT EDIT.")) {
		t.Errorf("%s is not Mockery-generated", file)
	}

	node, err := parser.ParseFile(token.NewFileSet(), file, raw, parser.SkipObjectResolution)
	if !assertNoError(t, err) {
		return
	}

	found := map[string]bool{}
	for _, decl := range node.Decls {
		method, ok := decl.(*ast.FuncDecl)
		if !ok || method.Recv == nil || len(method.Recv.List) != 1 {
			continue
		}

		receiver := method.Recv.List[0].Type
		if pointer, ok := receiver.(*ast.StarExpr); ok {
			receiver = pointer.X
		}

		if name, ok := receiver.(*ast.Ident); ok && name.Name == structname {
			found[method.Name.Name] = true
		}
	}

	if !found["EXPECT"] {
		t.Errorf("%s does not contain Testify mock %s", file, structname)
	}

	for _, method := range methods {
		if !found[method] {
			t.Errorf("%s is missing method %s", file, method)
		}
	}
}

func assertNoError(t *testing.T, err error) bool {
	t.Helper()

	if err != nil {
		t.Error(err)

		return false
	}

	return true
}
