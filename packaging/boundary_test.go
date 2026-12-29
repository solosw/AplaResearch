package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

const repo = "github.com/solosw/AplaResearch/"

func checkModuleBoundary(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := modfile.Parse(path, data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Module == nil || m.Module.Mod.Path != repo+filepath.ToSlash(dir) {
		t.Errorf("%s: module path must match the source directory", path)
	}
	for _, dep := range m.Require {
		name := dep.Mod.Path
		if name == "aplaresearch" || name == strings.TrimSuffix(repo, "/") || strings.HasPrefix(name, repo+"plugins/") {
			t.Errorf("%s: cannot depend on host or plugin module %s", path, name)
		}
	}
	for _, r := range m.Replace {
		if r.New.Version == "" && (r.Old.Path != repo+"sdk" || filepath.Clean(filepath.Join(dir, r.New.Path)) != "sdk") {
			t.Errorf("%s: unexpected local module replacement %s", path, r.New.Path)
		}
	}
}

// Check imports on every platform, including SDK and plugin tests. Integration
// fixtures may use concrete plugin IDs, but production host and SDK code may not.
func TestPluginBoundaries(t *testing.T) {
	t.Chdir("..")
	ids := map[string]bool{}
	manifests, err := filepath.Glob("plugins/*/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	checkModuleBoundary(t, "sdk")
	for _, path := range manifests {
		checkModuleBoundary(t, filepath.Dir(path))
		ids[filepath.Base(filepath.Dir(path))] = true
	}
	fset := token.NewFileSet()
	for _, dir := range []string{"cmd", "pages", "internal", "packaging", "sdk", "plugins"} {
		if dir == "plugins" && len(manifests) == 0 {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			owner := ""
			if dir == "plugins" {
				owner = strings.Split(filepath.ToSlash(path), "/")[1]
			}
			for _, imp := range file.Imports {
				name, _ := strconv.Unquote(imp.Path.Value)
				local := strings.TrimPrefix(name, repo)
				local = strings.TrimPrefix(local, "aplaresearch/")
				if pkg, found := strings.CutPrefix(local, "plugins/"); found {
					if id, _, _ := strings.Cut(pkg, "/"); owner == "" || owner != id {
						t.Errorf("%v: cannot import plugin implementation %s", fset.Position(imp.Pos()), name)
					}
				}
				if (owner != "" || dir == "sdk") && local != name && !strings.HasPrefix(local, "sdk/") && local != "sdk" && !strings.HasPrefix(local, "plugins/") {
					t.Errorf("%v: plugin or SDK cannot import host implementation %s", fset.Position(imp.Pos()), name)
				}
			}
			if owner == "" && !strings.HasSuffix(path, "_test.go") {
				ast.Inspect(file, func(n ast.Node) bool {
					lit, ok := n.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return true
					}
					value, _ := strconv.Unquote(lit.Value)
					if privatePluginLiteral(value, ids) {
						t.Errorf("%v: host references plugin-specific %q, use a declared capability", fset.Position(lit.Pos()), value)
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func privatePluginLiteral(value string, ids map[string]bool) bool {
	// Legacy private protocol names do not all use the package ID.
	if strings.HasPrefix(value, "chat.") || strings.HasPrefix(value, "shell-") || strings.HasPrefix(value, "chat-") {
		return true
	}
	for id := range ids {
		if value == id || strings.HasPrefix(value, id+".") || strings.HasSuffix(value, ":"+id) ||
			strings.Contains(value, ":"+id+":") || strings.TrimPrefix(value, "./") == "plugins/"+id {
			return true
		}
	}
	return false
}

func TestPluginBoundaryExamples(t *testing.T) {
	ids := map[string]bool{"example": true}
	for _, v := range []string{"example", "example.read", "rpc:example:foo", "./plugins/example", "chat.openPath", "shell-"} {
		if !privatePluginLiteral(v, ids) {
			t.Errorf("missed %q", v)
		}
	}
	for _, v := range []string{"example2", "apla.layout.registerPage", ".read", "plugins/*/plugin.json"} {
		if privatePluginLiteral(v, ids) {
			t.Errorf("false positive %q", v)
		}
	}
}
