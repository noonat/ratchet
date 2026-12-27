// Package conventions_test holds the tests of the project's conventions
// (ENG-16). The tests in this file run the real make check on a small module
// made from this one's Makefile and linter settings.
package conventions_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

const root = "../.."

// fixture makes the module, with what make check needs and the given files.
func fixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	sources := []string{"Makefile", ".golangci.yml", "go.mod", "go.sum"}
	for _, pattern := range []string{"internal/testutil/*.go", "internal/conventions/report/*.go", "internal/conventions/accept/*.go", "internal/errors/*.go", "docs/*.md"} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil || len(matches) == 0 {
			t.Fatalf("no files match %s: %v", pattern, err)
		}
		for _, m := range matches {
			if !strings.HasSuffix(m, "_test.go") {
				sources = append(sources, strings.TrimPrefix(m, root+"/"))
			}
		}
	}
	for _, name := range sources {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, name, string(content))
	}
	write(t, dir, "internal/conventions/evidence.txt", "")
	for name, content := range files {
		write(t, dir, name, content)
	}
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// makeCheck runs make check in the folder and returns its output and error.
func makeCheck(t *testing.T, dir string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "make", "check")
	cmd.Dir = dir
	// The folder is not a repository, and an empty .git folder above it makes
	// go build fail while it reads version control status.
	cmd.Env = testutil.MakeEnv("GOFLAGS=-buildvcs=false")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// otherOS is the platform that make check builds and vets but cannot test.
func otherOS() string {
	if runtime.GOOS == "darwin" {
		return "linux"
	}
	return "darwin"
}

// requirePass also checks that the run replaced the results of an earlier one.
func requirePass(t *testing.T, dir string) string {
	t.Helper()
	const stale = "the results of an earlier run\n"
	write(t, dir, ".build/check.json", stale)
	out, err := makeCheck(t, dir)
	if err != nil {
		t.Fatalf("make check: %v\n%s", err, out)
	}
	if !strings.Contains(out, "make check took ") {
		t.Errorf("make check did not print how long it took:\n%s", out)
	}
	results, err := os.ReadFile(filepath.Join(dir, ".build/check.json"))
	if err != nil || string(results) == stale || !strings.Contains(string(results), `"Action":"start"`) {
		t.Errorf("make check did not write its results: %v\n%s", err, results)
	}
	// The linter and go vet for the other platform report what these two
	// report on the fixtures, so only the echoed commands show that they ran.
	for _, command := range []string{
		"go vet ./...", "go vet -tags=live ./...",
		"GOOS=" + otherOS() + " go build -o /dev/null ./...", "GOOS=" + otherOS() + " go vet -tags=live ./...",
	} {
		if !strings.Contains(out, "\n"+command+"\n") {
			t.Errorf("make check did not run %q:\n%s", command, out)
		}
	}
	return out
}

// requireFailure checks that make check fails and prints each of want.
func requireFailure(t *testing.T, dir string, want ...string) {
	t.Helper()
	out, err := makeCheck(t, dir)
	if err == nil {
		t.Fatalf("make check passed:\n%s", out)
	}
	for _, w := range append(want, "make check took ") {
		if !strings.Contains(out, w) {
			t.Errorf("make check did not print %q:\n%s", w, out)
		}
	}
}

func TestCheckFailsOnUngroupedParameters(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-14/3")

	const source = `// Package fix is a fixture.
package fix

// Add returns the sum.
func Add(PARAMS) int { return a + b }
`
	dir := fixture(t, map[string]string{"fix/fix.go": strings.Replace(source, "PARAMS", "a int, b int", 1)})
	requireFailure(t, dir, "fix/fix.go", "fmt --diff")

	write(t, dir, "fix/fix.go", strings.Replace(source, "PARAMS", "a, b int", 1))
	requirePass(t, dir)
}

func TestCheckFailsOnAFileForTheOtherPlatform(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-12/1")

	other := otherOS()
	const broken = "package fix\n\nvar _ int = \"not an int\"\n"
	// go build reads no test file, so each kind of file is tried alone. The
	// files with the live tag are in no build of make test.
	for name, content := range map[string]string{
		"fix/fix_" + other + ".go":           broken,
		"fix/fix_" + other + "_test.go":      broken,
		"fix/fix_live_" + other + "_test.go": "//go:build live\n\n" + broken,
		"fix/fix_live_test.go":               "//go:build live\n\n" + broken,
	} {
		dir := fixture(t, map[string]string{
			"fix/fix.go": "// Package fix is a fixture.\npackage fix\n",
			name:         content,
		})
		requireFailure(t, dir, name)
	}
}

func TestCheckListsUnmarkedSlowTests(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-14/5")

	// The fixture's tests have to take a fixed time, which ENG-11 otherwise
	// rules out.
	dir := fixture(t, map[string]string{"fix/fix_test.go": `package fix

import (
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestUnmarked(t *testing.T) {
	t.Parallel()
	time.Sleep(2 * time.Second)
}

func TestMarked(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	time.Sleep(2 * time.Second)
}
`})
	out := requirePass(t, dir)
	if !strings.Contains(out, "did not call testutil.Slow:\n  github.com/noonat/ratchet/fix.TestUnmarked ") {
		t.Errorf("make check did not list the unmarked test:\n%s", out)
	}
	if strings.Contains(out, "TestMarked") {
		t.Errorf("make check listed the marked test:\n%s", out)
	}

	short := exec.CommandContext(t.Context(), "go", "test", "-short", "-v", "-run=TestMarked", "./fix")
	short.Dir = dir
	output, err := short.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "--- SKIP: TestMarked") {
		t.Errorf("go test -short did not skip the marked test: %v\n%s", err, output)
	}
}

func TestCheckFailsOnAnUnclothedReturn(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	const source = `// Package fix is a fixture.
package fix

// Pair returns two numbers.
func Pair() (a, b int) {
	a, b = 1, 2
	RETURN
}
`
	dir := fixture(t, map[string]string{"fix/fix.go": strings.Replace(source, "RETURN", "return", 1)})
	requireFailure(t, dir, "fix/fix.go", "fmt --diff")

	write(t, dir, "fix/fix.go", strings.Replace(source, "RETURN", "return a, b", 1))
	requirePass(t, dir)
}

func TestEachRunExecutesTheTestsIntoItsOwnResultsFile(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// The fixture's test records the results file that exists while it runs.
	dir := fixture(t, map[string]string{
		"fix/fix_test.go": `package fix

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRecord(t *testing.T) {
	t.Parallel()
	names, err := filepath.Glob("../.build/check.*")
	if err != nil {
		t.Fatal(err)
	}
	names = slices.DeleteFunc(names, func(n string) bool { return filepath.Base(n) == "check.json" })
	f, err := os.OpenFile("../names", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := fmt.Fprintln(f, names); err != nil {
		t.Fatal(err)
	}
}
`,
		// Go caches the result of this package's test if make check lets it.
		"still/still_test.go": `package still

import "testing"

func TestNothing(t *testing.T) {
	t.Parallel()
}
`,
	})
	requirePass(t, dir)
	if out := requirePass(t, dir); strings.Contains(out, "(cached)") {
		t.Errorf("make check reused a test result:\n%s", out)
	}

	content, err := os.ReadFile(filepath.Join(dir, "names"))
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Split(strings.TrimSpace(string(content)), "\n")
	if len(names) != 2 || names[0] == names[1] || names[0] == "[]" || names[1] == "[]" {
		t.Errorf("the two runs wrote to %v, want a file of its own for each", names)
	}
}

func TestCheckFailsWhenTheReportFails(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, nil)
	write(t, dir, "internal/conventions/report/main.go", `// Command report fails.
package main

import "os"

func main() { os.Exit(1) }
`)
	write(t, dir, "internal/conventions/report/report.go", "package main\n")
	requireFailure(t, dir, "go test -race")
}

func TestCheckFailsOnALintFinding(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, map[string]string{"fix/fix.go": `// Package fix is a fixture.
package fix

import "os"

// Leave ignores an error, which only the linter reports.
func Leave() { os.Chdir(".") }
`})
	requireFailure(t, dir, "errcheck")

	// Only a build with the live tag has this file.
	dir = fixture(t, map[string]string{
		"fix/fix.go": "// Package fix is a fixture.\npackage fix\n",
		"fix/live.go": `//go:build live

package fix

import "os"

// Leave ignores an error.
func Leave() { os.Chdir(".") }
`,
	})
	requireFailure(t, dir, "errcheck")
}

func TestCheckFailsOnAFailingTest(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, map[string]string{"fix/fix_test.go": `package fix

import "testing"

func TestBroken(t *testing.T) {
	t.Parallel()
	t.Error("the fixture's failure")
}
`})
	requireFailure(t, dir, "the fixture's failure", "--- FAIL: TestBroken")
}

func TestCheckFailsOnADataRace(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, map[string]string{"fix/fix_test.go": `package fix

import "testing"

func TestRace(t *testing.T) {
	t.Parallel()
	n := 0
	done := make(chan struct{})
	go func() {
		n++
		close(done)
	}()
	n++
	<-done
	t.Log(n)
}
`})
	requireFailure(t, dir, "DATA RACE")
}
