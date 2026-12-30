package conventions_test

import (
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// gitDir is the one folder that may start git (ENG-13).
const gitDir = "internal/git"

// gitCommand matches a shell line in which git is a command: at the start or
// after an operator, behind the words that a command can follow and behind
// assignments, with or without a path.
var gitCommand = regexp.MustCompile(
	`(?:^|[;&|(\n])\s*(?:(?:if|then|do|exec|!|\{)\s+)*(?:[A-Za-z_]\w*=\S*\s+)*(?:\S*/)?git(?:\s|$|[;&|)])`)

// commandOption matches the option of a shell that takes a command line: -c, or
// short options that end in c, such as -lc.
var commandOption = regexp.MustCompile(`^-[A-Za-z]*c$`)

// gitCalls reads every file of the tree that is not a test, and returns each
// string that starts git, split by whether the file is in internal/git. It finds
// these forms, and no other, since a scan of the source cannot see what a
// program builds as it runs:
//   - the program, "git" or a path that ends in it, written anywhere or as a
//     constant in a list or call
//   - a list element that begins "git "
//   - in a list or call, the string after "-c", or after short options that end
//     in c, in which git is a command as gitCommand reads it
//
// A constant counts when the file's package declares it. A message that names git
// is in no list and follows no "-c".
func gitCalls(t *testing.T, tree string) (allowed, forbidden []string) {
	t.Helper()
	files := goFiles(t, tree)
	constants := packageConstants(files)
	for _, f := range files {
		if f.test {
			continue
		}
		consts := constants[f.dir]
		found := map[token.Pos]string{}
		report := func(n ast.Node, value string) {
			found[n.Pos()] = f.at(n) + ": " + strconv.Quote(value)
		}
		isProgram := func(value string) bool { return value == "git" || strings.HasSuffix(value, "/git") }
		// arguments checks the elements of a list or the arguments of a call.
		arguments := func(elements []ast.Expr, listed bool) {
			after := ""
			for _, element := range elements {
				if pair, ok := element.(*ast.KeyValueExpr); ok {
					element = pair.Value
				}
				whole, known := constantText(element, consts)
				if _, named := element.(*ast.Ident); named && known && isProgram(whole) {
					report(element, whole)
				}
				// A line can be joined from parts, of which the first says what
				// runs.
				first := element
				for {
					joined, ok := first.(*ast.BinaryExpr)
					if !ok {
						break
					}
					first = joined.X
				}
				if value, _ := constantText(first, consts); listed && strings.HasPrefix(value, "git ") {
					report(first, value)
				} else if commandOption.MatchString(after) && gitCommand.MatchString(whole) {
					report(first, value)
				}
				after = whole
			}
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ImportSpec:
				return false
			case *ast.CompositeLit:
				arguments(n.Elts, true)
			case *ast.CallExpr:
				arguments(n.Args, false)
			case *ast.BasicLit:
				if value, ok := constantText(n, nil); ok && isProgram(value) {
					report(n, value)
				}
			}
			return true
		})
		for _, at := range found {
			if f.dir == gitDir {
				allowed = append(allowed, at)
			} else {
				forbidden = append(forbidden, at)
			}
		}
	}
	slices.Sort(allowed)
	slices.Sort(forbidden)
	return allowed, forbidden
}

// constantText returns what is known of the string that the expression makes:
// literals, the constants given, and those joined. A part that is not known is
// left out, and ok is false.
func constantText(e ast.Expr, constants map[string]string) (text string, ok bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			value, err := strconv.Unquote(e.Value)
			return value, err == nil
		}
	case *ast.Ident:
		value, ok := constants[e.Name]
		return value, ok
	case *ast.ParenExpr:
		return constantText(e.X, constants)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			left, leftOK := constantText(e.X, constants)
			right, rightOK := constantText(e.Y, constants)
			return left + right, leftOK && rightOK
		}
	}
	return "", false
}

// packageConstants returns the string constants of each folder's files that are
// not tests, also those declared in a function.
func packageConstants(files []goFile) map[string]map[string]string {
	constants := map[string]map[string]string{}
	// A constant can be made from one that is declared later, so the files are
	// read until no more are found.
	for more := true; more; {
		more = false
		for _, f := range files {
			if f.test {
				continue
			}
			if constants[f.dir] == nil {
				constants[f.dir] = map[string]string{}
			}
			ast.Inspect(f.ast, func(n ast.Node) bool {
				decl, ok := n.(*ast.GenDecl)
				if !ok || decl.Tok != token.CONST {
					return true
				}
				for _, spec := range decl.Specs {
					value, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, name := range value.Names {
						if _, done := constants[f.dir][name.Name]; done || i >= len(value.Values) {
							continue
						}
						if text, ok := constantText(value.Values[i], constants[f.dir]); ok {
							constants[f.dir][name.Name] = text
							more = true
						}
					}
				}
				return false
			})
		}
	}
	return constants
}

func TestOnlyTheGitPackageStartsGit(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-13/1")

	allowed, forbidden := gitCalls(t, root)
	for _, found := range forbidden {
		t.Errorf("%s: only %s starts git", found, gitDir)
	}
	// The scan finds the call that is allowed, so it reads what it should
	// (ENG-10).
	if len(allowed) == 0 {
		t.Errorf("found no call of git in %s", gitDir)
	}
}

func TestStrayGitCallsAreFound(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-13/1")

	tree := t.TempDir()
	for name, content := range map[string]string{
		"internal/git/g.go": "package git\n\nvar a = lookPath(\"git\")\n",
		"engine/program.go": "package engine\n\nvar a = proc.LookPath(\"git\", nil)\n",
		"engine/path.go":    "package engine\n\nvar a = proc.Cmd{Path: \"/usr/bin/git\"}\n",
		"engine/shell.go":   "package engine\n\nvar a = []string{\"-c\", \"git status\"}\n",
		"engine/joined.go":  gitCallFixture(t, "joined.go.txt"),
		"engine/forms.go":   gitCallFixture(t, "forms.go.txt"),
		"engine/names.go":   "package engine\n\nconst status = tool + \" status\"\n\nconst tool = \"gi\" + \"t\"\n",
		"engine/fine.go":    gitCallFixture(t, "fine.go.txt"),
		"engine/a_test.go":  "package engine\n\nvar b = exec.Command(\"git\")\n",
	} {
		write(t, tree, name, content)
	}

	allowed, forbidden := gitCalls(t, tree)
	want := []string{
		`engine/forms.go:10: "git"`,
		`engine/forms.go:11: "git"`,
		`engine/forms.go:12: "git status"`,
		`engine/forms.go:13: "true\ngit add "`,
		`engine/forms.go:14: "if git diff; then true; fi"`,
		`engine/forms.go:15: "true; then git add ."`,
		`engine/forms.go:16: "while true; do git gc; done"`,
		`engine/forms.go:17: "exec /usr/bin/git gc"`,
		`engine/forms.go:18: "! git diff"`,
		`engine/forms.go:19: "{ git gc; }"`,
		`engine/forms.go:20: "if ! X=1 git diff; then true; fi"`,
		`engine/forms.go:5: "git status"`,
		`engine/forms.go:6: "/usr/bin/git status"`,
		`engine/forms.go:7: "cd x && git add ."`,
		`engine/forms.go:8: "GIT_DIR=x git add ."`,
		`engine/forms.go:9: "git status"`,
		`engine/joined.go:5: "git add "`,
		`engine/path.go:3: "/usr/bin/git"`,
		`engine/program.go:3: "git"`,
		`engine/shell.go:3: "git status"`,
	}
	if !slices.Equal(forbidden, want) {
		t.Errorf("found:\n%s\nwant:\n%s", strings.Join(forbidden, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(allowed, []string{`internal/git/g.go:3: "git"`}) {
		t.Errorf("allowed %q", allowed)
	}
}

// gitCallFixture returns a source file of testdata/gitcalls.
func gitCallFixture(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "gitcalls", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
