package conventions_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// errorsPackage is the one folder that may import what errorImports lists.
const errorsPackage = "internal/errors"

// errorImports walks every Go file in the tree, whatever its build constraints.
// It returns each import of the standard library's errors or of
// github.com/cockroachdb/errors as "file:line: path", split by whether the file
// is in internal/errors, and the number of files read.
func errorImports(t *testing.T, tree string) (allowed, forbidden []string, files int) {
	t.Helper()
	err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != tree && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(tree, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			const module = "github.com/cockroachdb/errors"
			if imported != "errors" && imported != module && !strings.HasPrefix(imported, module+"/") {
				continue
			}
			found := fmt.Sprintf("%s:%d: %s", name, set.Position(spec.Pos()).Line, imported)
			if filepath.ToSlash(filepath.Dir(name)) == errorsPackage {
				allowed = append(allowed, found)
			} else {
				forbidden = append(forbidden, found)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return allowed, forbidden, files
}

func TestOnlyTheErrorsPackageImportsErrors(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-18/2")

	allowed, forbidden, files := errorImports(t, root)
	for _, found := range forbidden {
		t.Errorf("%s: only %s may import it", found, errorsPackage)
	}
	// The floors fail a walk or a match that found nothing (ENG-10).
	if files < 20 || len(allowed) < 2 {
		t.Errorf("read %d files and found %v in %s", files, allowed, errorsPackage)
	}
}

func TestForbiddenErrorImportsAreFound(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-18/2")

	tree := t.TempDir()
	for name, content := range map[string]string{
		"internal/errors/e.go":       "package errors\n\nimport (\n\t\"errors\"\n\n\t\"github.com/cockroachdb/errors/errbase\"\n)\n",
		"internal/errors/sub/s.go":   "package sub\n\nimport \"errors\"\n",
		"internal/myerrors/m.go":     "package myerrors\n\nimport \"errors\"\n",
		"other/internal/errors/o.go": "package errors\n\nimport \"errors\"\n",
		"a/a_test.go":                "package a\n\nimport crdb \"github.com/cockroachdb/errors\"\n",
		"a/live.go":                  "//go:build live\n\npackage a\n\nimport . \"github.com/cockroachdb/errors/oserror\"\n",
		"a/fine.go":                  "package a\n\nimport (\n\t\"github.com/noonat/ratchet/internal/errors\"\n\t\"github.com/cockroachdb/errorsbutnot\"\n)\n",
		"a/testdata/t.go":            "package t\n\nimport \"errors\"\n",
		".hidden/h.go":               "package h\n\nimport \"errors\"\n",
		"a/notgo.txt":                "import \"errors\"\n",
	} {
		write(t, tree, name, content)
	}

	allowed, forbidden, files := errorImports(t, tree)
	wantAllowed := []string{
		"internal/errors/e.go:4: errors",
		"internal/errors/e.go:6: github.com/cockroachdb/errors/errbase",
	}
	wantForbidden := []string{
		"a/a_test.go:3: github.com/cockroachdb/errors",
		"a/live.go:5: github.com/cockroachdb/errors/oserror",
		"internal/errors/sub/s.go:3: errors",
		"internal/myerrors/m.go:3: errors",
		"other/internal/errors/o.go:3: errors",
	}
	if !slices.Equal(allowed, wantAllowed) || !slices.Equal(forbidden, wantForbidden) || files != 7 {
		t.Errorf("allowed %q\nforbidden %q\nfiles %d", allowed, forbidden, files)
	}
}
