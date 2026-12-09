package clocktest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// ModuleTree is the source tree of the Go module a test runs in, for a test that holds a rule over
// every file of it.
type ModuleTree struct {
	// Root is the directory holding go.mod.
	Root string
	// Path is the module path go.mod names.
	Path string
}

// FindModuleTree is the module the working directory is in, found by walking up to go.mod; it
// fails t when there is none.
func FindModuleTree(t testing.TB) ModuleTree {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if rest, ok := strings.CutPrefix(line, "module "); ok {
					return ModuleTree{Root: dir, Path: strings.TrimSpace(rest)}
				}
			}
			t.Fatalf("%s/go.mod names no module", dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}

// GoFiles calls visit with the path of every Go file in the tree, test files included, skipping
// hidden directories, node_modules, vendor and frontend.
func (m ModuleTree) GoFiles(t testing.TB, visit func(path string)) {
	t.Helper()
	err := filepath.WalkDir(m.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != m.Root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "frontend") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".go") {
			visit(path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Rel is path, a file in the tree, relative to Root and slash-separated.
func (m ModuleTree) Rel(path string) string {
	rel, _ := filepath.Rel(m.Root, path)
	return filepath.ToSlash(rel)
}

// Imports maps each package's import path to the paths its Go files import, test files included,
// whatever their build tags.
func (m ModuleTree) Imports(t testing.TB) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	m.GoFiles(t, func(path string) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return
		}
		pkg := m.Path
		if dir := m.Rel(filepath.Dir(path)); dir != "." {
			pkg += "/" + dir
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err == nil {
				found[pkg] = append(found[pkg], imported)
			}
		}
	})
	return found
}
