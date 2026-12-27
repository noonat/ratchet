package conventions_test

import (
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// testutilDir is test code, though its files do not end in _test.go: only test
// files import it (ENG-18).
const testutilDir = "internal/testutil"

// allowedModules reads ENG-4's table and its line of test-only modules.
func allowedModules(t *testing.T, tree string) (allowed, testOnly []string) {
	t.Helper()
	section := requirement(t, tree, "ENG-4")
	allowed = tableNames(section)
	_, after, _ := strings.Cut(section, "\nTest-only: ")
	paragraph, _, _ := strings.Cut(after, "\n\n")
	for _, name := range codeNames(paragraph) {
		if strings.Contains(name, "/") {
			testOnly = append(testOnly, name)
		}
	}
	return allowed, testOnly
}

func inModules(imported string, modules []string) bool {
	return slices.ContainsFunc(modules, func(m string) bool {
		return imported == m || strings.HasPrefix(imported, m+"/")
	})
}

// dependencyFaults checks each import of each file in the tree (ENG-3), and
// returns the faults and the folders that hold a package.
//
// Each import is checked where it is written, so the walk covers the closure of
// every package: a module outside the lists is reached only through a file that
// imports it, and code that is not a test reaches a test-only module only
// through a file that imports it or imports testutil.
func dependencyFaults(t *testing.T, tree string) (faults, packages []string) {
	t.Helper()
	allowed, testOnly := allowedModules(t, tree)
	files := goFiles(t, tree)
	for _, f := range files {
		packages = append(packages, f.dir)
	}
	slices.Sort(packages)
	packages = slices.Compact(packages)

	for _, f := range files {
		isTest := f.test || f.dir == testutilDir
		for spec, imported := range f.imports() {
			fault := ""
			if dir, ok := moduleDir(imported); ok {
				if !slices.Contains(packages, dir) {
					fault = "has no package on disk that the walk covers"
				} else if dir == testutilDir && !isTest {
					fault = "is test code, and only test code may import it"
				}
			} else if imported == "C" {
				// The build needs no C compiler (ENG-1). A test file cannot
				// import C, and internal/testutil is not in the binary.
				if !isTest {
					fault = "needs a C compiler, which ENG-1 rules out"
				}
			} else if !standard(imported) && !inModules(imported, allowed) {
				if !inModules(imported, testOnly) {
					fault = "is from a module that ENG-4 does not list"
				} else if !isTest {
					fault = "is from a test-only module, and only test code may import it"
				}
			}
			if fault != "" {
				faults = append(faults, f.at(spec)+": "+imported+" "+fault)
			}
		}
	}
	slices.Sort(faults)
	return faults, packages
}

// standard reports whether the path is a package of the standard library. A dot
// in the first element is not enough to tell, because a module that go.mod
// replaces need not have one.
func standard(imported string) bool {
	info, err := os.Stat(filepath.Join(build.Default.GOROOT, "src", imported))
	return err == nil && info.IsDir()
}

func TestOnlyAllowedModulesAreImported(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-3/1")
	testutil.Covers(t, "ENG-3/2")
	testutil.Covers(t, "ENG-3/3")
	testutil.Covers(t, "ENG-4/1")

	faults, packages := dependencyFaults(t, root)
	for _, fault := range faults {
		t.Error(fault)
	}
	// The floors fail a walk or a table that gave nothing (ENG-10).
	allowed, testOnly := allowedModules(t, root)
	if len(packages) < 7 || len(allowed) < 5 || len(testOnly) < 1 {
		t.Errorf("walked %v, allowed %v, test-only %v", packages, allowed, testOnly)
	}
	for _, listed := range notWalked(t, root, packages) {
		t.Errorf("go list found %s, which the walk did not", listed)
	}
}

// notWalked returns the packages of the tree's module that are not among the
// walked folders. go list finds packages its own way, so it shows what a walk
// missed.
func notWalked(t *testing.T, tree string, packages []string) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-tags=live", "./...")
	cmd.Dir = tree
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var missed []string
	for _, listed := range strings.Fields(string(out)) {
		if dir, ok := moduleDir(listed); !ok || !slices.Contains(packages, dir) {
			missed = append(missed, listed)
		}
	}
	return missed
}

func TestAWalkThatMissesAPackageIsFound(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-3/3")

	tree := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":   "module " + modulePath + "\n\ngo 1.26\n",
		"a/a.go":   "package a\n",
		"b/b.go":   "package b\n",
		"c/c.go":   "//go:build live\n\npackage c\n",
		"b/b2.txt": "",
	} {
		write(t, tree, name, content)
	}

	want := []string{modulePath + "/b", modulePath + "/c"}
	if missed := notWalked(t, tree, []string{"a"}); !slices.Equal(missed, want) {
		t.Errorf("not walked = %v, want %v", missed, want)
	}
}

func TestDependencyFaultsAreFound(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-3/1")
	testutil.Covers(t, "ENG-3/2")
	testutil.Covers(t, "ENG-4/1")

	const doc = "# Engineering\n\n### ENG-4. Modules\n\n| Module | Use |\n| --- | --- |\n" +
		"| `example.com/allowed` | `example.com/not-a-row` |\n\nTest-only: `example.com/asserts`, for tests\n(ENG-11).\n\n" +
		"`example.com/mentioned` is not listed.\n\n**Rejected.**\n\n| Module | Why |\n| --- | --- |\n| `example.com/rejected` | x |\n\n### ENG-5. Next\n\n| `example.com/later` | x |\n"
	imports := func(paths ...string) string {
		content := "package p\n\n"
		for _, p := range paths {
			content += "import _ \"" + p + "\"\n"
		}
		return content
	}
	const ownPrefix = modulePath + "/"
	tree := t.TempDir()
	for name, content := range map[string]string{
		"docs/engineering.md": doc,
		"ok/a.go":             imports("fmt", "go/ast", "example.com/allowed", "example.com/allowed/sub", ownPrefix+"ok"),
		"ok/a_test.go":        imports("example.com/asserts", ownPrefix+"internal/testutil"),
		// The fixture's own testutil is test code.
		"internal/testutil/t.go": imports("C", "example.com/asserts/matchers"),
		"direct/a.go":            imports("example.com/asserts"),
		"between/a.go":           imports(ownPrefix + "helper"),
		"helper/a.go":            imports("example.com/asserts/sub"),
		"through/a.go":           imports(ownPrefix + "internal/testutil"),
		"unlisted/a.go":          imports("example.com/other", "example.com/allowedbutnot"),
		"row/a.go":               imports("example.com/not-a-row", "example.com/later", "example.com/mentioned", "example.com/rejected"),
		"cgo/a.go":               imports("C"),
		"dotless/a.go":           imports("replaced/module"),
		"live/a_test.go":         "//go:build live\n\n" + imports("example.com/live"),
		"other/a_plan9.go":       imports("example.com/plan9"),
		"gone/a.go":              imports(ownPrefix + "testdata/hidden"),
		"testdata/hidden/a.go":   imports("example.com/skipped"),
		"_skipped/a.go":          imports("example.com/skipped"),
		"nested/go.mod":          "module nested\n",
		"nested/a.go":            imports("example.com/skipped"),
		"ok/_skipped.go":         imports("example.com/skipped"),
		"ok/testutil/a.go":       imports("example.com/asserts"),
	} {
		write(t, tree, name, content)
	}

	faults, _ := dependencyFaults(t, tree)
	const (
		unlistedSuffix = " is from a module that ENG-4 does not list"
		testOnlySuffix = " is from a test-only module, and only test code may import it"
	)
	want := []string{
		"cgo/a.go:3: C needs a C compiler, which ENG-1 rules out",
		"direct/a.go:3: example.com/asserts" + testOnlySuffix,
		"dotless/a.go:3: replaced/module" + unlistedSuffix,
		"gone/a.go:3: " + ownPrefix + "testdata/hidden has no package on disk that the walk covers",
		"helper/a.go:3: example.com/asserts/sub" + testOnlySuffix,
		"live/a_test.go:5: example.com/live" + unlistedSuffix,
		"ok/testutil/a.go:3: example.com/asserts" + testOnlySuffix,
		"other/a_plan9.go:3: example.com/plan9" + unlistedSuffix,
		"row/a.go:3: example.com/not-a-row" + unlistedSuffix,
		"row/a.go:4: example.com/later" + unlistedSuffix,
		"row/a.go:5: example.com/mentioned" + unlistedSuffix,
		"row/a.go:6: example.com/rejected" + unlistedSuffix,
		"through/a.go:3: " + ownPrefix + "internal/testutil is test code, and only test code may import it",
		"unlisted/a.go:3: example.com/other" + unlistedSuffix,
		"unlisted/a.go:4: example.com/allowedbutnot" + unlistedSuffix,
	}
	if !slices.Equal(faults, want) {
		t.Errorf("faults:\n%s\nwant:\n%s", strings.Join(faults, "\n"), strings.Join(want, "\n"))
	}
}
