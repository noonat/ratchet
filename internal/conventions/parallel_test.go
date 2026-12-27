package conventions_test

import (
	"go/ast"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// notParallelPrefix starts the comment that says why a test cannot run in
// parallel.
const notParallelPrefix = "Not parallel: "

// testsNotParallel returns each test function that neither calls Parallel nor
// says why it cannot, and the number of test functions found.
func testsNotParallel(t *testing.T, tree string) (without []string, tests int) {
	t.Helper()
	for _, f := range goFiles(t, tree) {
		if !f.test {
			continue
		}
		for _, decl := range f.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			param, ok := testParam(fn)
			if !ok {
				continue
			}
			tests++
			if !callsParallel(fn.Body, param) && !saysWhyNot(f.ast, fn) {
				without = append(without, f.at(fn)+": "+fn.Name.Name)
			}
		}
	}
	slices.Sort(without)
	return without, tests
}

// testParam returns the name of the *testing.T of a test function, as go test
// finds them.
func testParam(fn *ast.FuncDecl) (string, bool) {
	rest, ok := strings.CutPrefix(fn.Name.Name, "Test")
	first, _ := utf8.DecodeRuneInString(rest)
	if !ok || fn.Recv != nil || (rest != "" && unicode.IsLower(first)) || len(fn.Type.Params.List) != 1 {
		return "", false
	}
	field := fn.Type.Params.List[0]
	star, ok := field.Type.(*ast.StarExpr)
	if !ok {
		return "", false
	}
	// The package's name is not checked, so that another name for testing does
	// not hide a test. TestMain takes a *testing.M.
	if sel, ok := star.X.(*ast.SelectorExpr); !ok || sel.Sel.Name != "T" {
		return "", false
	}
	if len(field.Names) != 1 {
		return "", true
	}
	return field.Names[0].Name, true
}

// callsParallel reports whether the test itself calls Parallel. A call in a
// function literal, such as a subtest, does not count.
func callsParallel(body *ast.BlockStmt, param string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Parallel" {
				x, ok := sel.X.(*ast.Ident)
				found = found || (ok && x.Name == param)
			}
		}
		return true
	})
	return found
}

// saysWhyNot reports whether a comment in the function, or above it, gives a
// reason.
func saysWhyNot(file *ast.File, fn *ast.FuncDecl) bool {
	start := fn.Pos()
	if fn.Doc != nil {
		start = fn.Doc.Pos()
	}
	for _, group := range file.Comments {
		if group.Pos() < start || group.End() > fn.End() {
			continue
		}
		for line := range strings.Lines(group.Text()) {
			// Text drops trailing space, so a comment with no reason does not
			// have the space that ends notParallelPrefix.
			if strings.HasPrefix(line, notParallelPrefix) {
				return true
			}
		}
	}
	return false
}

func TestEveryTestRunsInParallel(t *testing.T) {
	t.Parallel()

	without, tests := testsNotParallel(t, root)
	for _, test := range without {
		t.Errorf("%s calls no t.Parallel(), and no comment starting %q says why", test, notParallelPrefix)
	}
	// The floor fails a walk or a match that found nothing (ENG-10).
	if tests < 50 {
		t.Errorf("found %d tests", tests)
	}
}

func TestSerialTestsAreFound(t *testing.T) {
	t.Parallel()

	const source = `package p

func TestParallel(t *testing.T) { t.Parallel() }

func TestAfterAStatement(u *testing.T) {
	if true {
		u.Parallel()
	}
}

// TestAbove needs the process's folder.
//
// Not parallel: it changes the working directory.
func TestAbove(t *testing.T) {}

func TestInside(t *testing.T) {
	// Not parallel: it sets a variable.
}

func TestNeither(t *testing.T) {}

// TestPlainComment runs alone.
func TestPlainComment(t *testing.T) {}

// Not parallel: 
func TestNoReason(t *testing.T) {}

func TestOnlySubtest(t *testing.T) {
	t.Run("a", func(t *testing.T) { t.Parallel() })
}

func TestOtherParallel(t *testing.T) { other.Parallel() }

// Not parallel: this comment belongs to nothing below.

func TestAfterAStrayComment(t *testing.T) {}

func Test_underscore(t *testing.T) {}

func Test(t *testing.T) {}

func TestUnnamed(*testing.T) {}

func Testimony(t *testing.T) {}

func TestMain(m *testing.M) {}

func TestHelper(t *testing.T, name string) {}

func (s suite) TestMethod(t *testing.T) {}
`
	tree := t.TempDir()
	write(t, tree, "a/a_test.go", source)
	write(t, tree, "a/live_plan9_test.go", "//go:build live\n\npackage p\n\nfunc TestLive(t *testing.T) {}\n")
	write(t, tree, "a/not_a_test.go.txt", source)
	write(t, tree, "a/source.go", "package p\n\nfunc TestSource(t *testing.T) {}\n")

	without, tests := testsNotParallel(t, tree)
	want := []string{
		"a/a_test.go:20: TestNeither",
		"a/a_test.go:23: TestPlainComment",
		"a/a_test.go:26: TestNoReason",
		"a/a_test.go:28: TestOnlySubtest",
		"a/a_test.go:32: TestOtherParallel",
		"a/a_test.go:36: TestAfterAStrayComment",
		"a/a_test.go:38: Test_underscore",
		"a/a_test.go:40: Test",
		"a/a_test.go:42: TestUnnamed",
		"a/live_plan9_test.go:5: TestLive",
	}
	slices.Sort(want)
	if !slices.Equal(without, want) || tests != 14 {
		t.Errorf("found %d tests, without:\n%s\nwant:\n%s", tests, strings.Join(without, "\n"), strings.Join(want, "\n"))
	}
}
