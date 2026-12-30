package conventions_test

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.Main(m)
}

// platforms are those of ENG-1's release binaries.
var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

// builds are the builds whose test binaries run: each platform, without the
// live tag as in make check, and with it as in make check-live.
func builds() map[string]build.Context {
	contexts := map[string]build.Context{}
	for _, platform := range platforms {
		for name, tags := range map[string][]string{platform: nil, platform + " live": {"live"}} {
			context := build.Default
			context.GOOS, context.GOARCH, _ = strings.Cut(platform, "/")
			context.BuildTags = tags
			contexts[name] = context
		}
	}
	return contexts
}

// packagesWithTests walks the tree and returns the folders that hold a test
// file, and those among them that lack a TestMain that calls testutil.Main in
// one of the builds that has a test file of the folder.
func packagesWithTests(t *testing.T, tree string) (all, without []string) {
	t.Helper()
	// tests and calls hold, for each folder, the builds that have a test file
	// and the TestMain.
	tests, calls := map[string]map[string]bool{}, map[string]map[string]bool{}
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
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		dir, err := filepath.Rel(tree, filepath.Dir(path))
		if err != nil {
			return err
		}
		if tests[dir] == nil {
			tests[dir], calls[dir] = map[string]bool{}, map[string]bool{}
		}
		main := callsMain(file)
		for name, context := range builds() {
			built, err := context.MatchFile(filepath.Dir(path), d.Name())
			if err != nil {
				return err
			}
			if built {
				tests[dir][name] = true
				if main {
					calls[dir][name] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, on := range tests {
		all = append(all, dir)
		if len(calls[dir]) < len(on) {
			without = append(without, dir)
		}
	}
	slices.Sort(all)
	slices.Sort(without)
	return all, without
}

func callsMain(file *ast.File) bool {
	found := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "TestMain" {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					pkg, ok := sel.X.(*ast.Ident)
					found = found || (ok && pkg.Name == "testutil" && sel.Sel.Name == "Main")
				}
			}
			return true
		})
	}
	return found
}

func TestEveryPackageWithTestsCallsMain(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/5")

	all, without := packagesWithTests(t, root)
	for _, dir := range without {
		t.Errorf("%s has tests, and no TestMain that calls testutil.Main in every build of %v, with and without live", dir, platforms)
	}
	// The floor fails a walk that found nothing (ENG-10).
	if len(all) < 5 {
		t.Errorf("found tests in %v, want at least 5 packages", all)
	}
}

func TestPackagesWithoutMainAreFound(t *testing.T) {
	t.Parallel()

	const (
		main  = "package p\n\nfunc TestMain(m *testing.M) { testutil.Main(m) }\n"
		plain = "package p\n\nfunc TestA(t *testing.T) {}\n"
	)
	tree := t.TempDir()
	for name, content := range map[string]string{
		"good/main_test.go":         main,
		"good/other_test.go":        plain,
		"none/a_test.go":            plain,
		"other/main_test.go":        "package p\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n",
		"elsewhere/main_test.go":    "package p\n\nfunc TestMain(m *testing.M) { other.Main(m) }\n",
		"notmain/a_test.go":         "package p\n\nfunc TestA(t *testing.T) { testutil.Main(nil) }\n",
		"live/a_test.go":            plain,
		"linux/a_test.go":           plain,
		"name/a_test.go":            plain,
		"arch/a_test.go":            plain,
		"split/a_test.go":           plain,
		"notlive/a_test.go":         plain,
		"notlive/main_test.go":      "//go:build !live\n\n" + main,
		"liveonly/a_test.go":        "//go:build live\n\n" + plain,
		"liveok/main_test.go":       "//go:build live\n\n" + main,
		"liveok/a_test.go":          "//go:build live\n\n" + plain,
		"live/main_test.go":         "//go:build live\n\n" + main,
		"linux/main_test.go":        "//go:build linux\n\n" + main,
		"name/main_linux_test.go":   main,
		"arch/main_amd64_test.go":   main,
		"split/main_linux_test.go":  main,
		"split/main_darwin_test.go": main,
		"source/a.go":               "package p\n",
		"testdata/a/a_test.go":      plain,
		".hidden/deep/a_test.go":    plain,
	} {
		write(t, tree, name, content)
	}

	all, without := packagesWithTests(t, tree)
	if want := []string{"arch", "elsewhere", "good", "linux", "live", "liveok", "liveonly", "name", "none", "notlive", "notmain", "other", "split"}; !slices.Equal(all, want) {
		t.Errorf("packages with tests = %v, want %v", all, want)
	}
	if want := []string{"arch", "elsewhere", "linux", "live", "liveonly", "name", "none", "notlive", "notmain", "other"}; !slices.Equal(without, want) {
		t.Errorf("packages without Main = %v, want %v", without, want)
	}
}
