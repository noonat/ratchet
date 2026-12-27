package conventions_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// modulePath is the module's path, as in go.mod.
const modulePath = "github.com/noonat/ratchet"

// goFile is one parsed Go file of a tree.
type goFile struct {
	// name is the file's path in the tree, with slashes, and dir is its folder,
	// "." for the root.
	name, dir string
	test      bool
	set       *token.FileSet
	ast       *ast.File
}

// at returns the file and line of a node, for a failure message.
func (f goFile) at(n ast.Node) string {
	return f.name + ":" + strconv.Itoa(f.set.Position(n.Pos()).Line)
}

// imports returns the path of each import with its spec.
func (f goFile) imports() map[*ast.ImportSpec]string {
	paths := map[*ast.ImportSpec]string{}
	for _, spec := range f.ast.Imports {
		// The parser accepts only a valid string literal here.
		imported, _ := strconv.Unquote(spec.Path.Value)
		paths[spec] = imported
	}
	return paths
}

// goFiles parses every Go file of the module in the tree, whatever its build
// constraints, so that a check does not miss a file for another platform or
// with the live tag. It skips what the go command skips, and nested modules.
func goFiles(t *testing.T, tree string) []goFile {
	t.Helper()
	var files []goFile
	err := filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		skipped := strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")
		if d.IsDir() {
			if p == tree {
				return nil
			}
			if skipped || d.Name() == "testdata" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if skipped || !strings.HasSuffix(p, ".go") {
			return nil
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, p, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(tree, p)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		files = append(files, goFile{
			name: name, dir: path.Dir(name), test: strings.HasSuffix(name, "_test.go"), set: set, ast: file,
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// moduleDir returns the folder of an import from this module.
func moduleDir(imported string) (string, bool) {
	if imported == modulePath {
		return ".", true
	}
	return strings.CutPrefix(imported, modulePath+"/")
}

// requirement returns the text of one requirement in docs/engineering.md.
func requirement(t *testing.T, tree, id string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(tree, "docs", "engineering.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(content), "\n### "+id+". ")
	if !found {
		t.Fatalf("docs/engineering.md has no requirement %s", id)
	}
	section, _, _ := strings.Cut(after, "\n##")
	return section
}

// code matches a name written as code in a document.
var code = regexp.MustCompile("`([^`]+)`")

func codeNames(text string) []string {
	var names []string
	for _, m := range code.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	return names
}

// tableNames returns the names written as code in the first cell of each row of
// the first table in a requirement. A later table, such as one of rejected
// choices, lists nothing that the requirement allows.
func tableNames(section string) []string {
	var names []string
	table := false
	for line := range strings.Lines(section) {
		row, ok := strings.CutPrefix(line, "| ")
		if !ok {
			if table {
				break
			}
			continue
		}
		table = true
		cell, _, _ := strings.Cut(row, "|")
		names = append(names, codeNames(cell)...)
	}
	return names
}

// fixtureFiles returns the files under testdata/<name>, by their paths in that
// folder. The go command reads no testdata folder, so a file there can hold a
// fault.
func fixtureFiles(t *testing.T, name string) map[string]string {
	t.Helper()
	files := map[string]string{}
	tree := os.DirFS(filepath.Join("testdata", name))
	err := fs.WalkDir(tree, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := fs.ReadFile(tree, p)
		files[p] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("testdata/%s holds no file", name)
	}
	return files
}
