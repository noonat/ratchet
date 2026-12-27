// Package conventions_test holds the tests of the project's conventions
// (ENG-16). The tests in this file run this module's Makefile, with its linter
// settings, on small modules. Each runs the one target that shows its fault,
// because a whole make check takes several times the CPU, and concurrent linters
// wait for each other. wiring_test.go proves that make check runs each target.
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

// settings are the files that the targets before names need.
var settings = []string{"Makefile", ".golangci.yml", "go.mod", "go.sum"}

// bare makes a module with the settings and the given files, for fmt-check,
// lint, vet and cross.
func bare(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range settings {
		copyFile(t, dir, name)
	}
	for name, content := range files {
		write(t, dir, name, content)
	}
	return dir
}

func copyFile(t *testing.T, dir, name string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, name, string(content))
}

// fixture makes a module with what every target needs and the given files.
func fixture(t *testing.T, files map[string]string) string {
	t.Helper()
	var sources []string
	for _, pattern := range []string{"internal/testutil/*.go", "internal/conventions/cmd/report/*.go", "internal/conventions/cmd/accept/*.go", "internal/errors/*.go", "docs/*.md"} {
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
	dir := bare(t, nil)
	for _, name := range sources {
		copyFile(t, dir, name)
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

// otherOS is the platform that make check builds and vets but cannot test.
func otherOS() string {
	if runtime.GOOS == "darwin" {
		return "linux"
	}
	return "darwin"
}

// requirePass runs the target, and checks that it replaced the results of an
// earlier run.
func requirePass(t *testing.T, dir, target string) string {
	t.Helper()
	const stale = "the results of an earlier run\n"
	write(t, dir, ".build/check.json", stale)
	out, err := makeTarget(t, dir, target)
	if err != nil {
		t.Fatalf("make %s: %v\n%s", target, err, out)
	}
	results, err := os.ReadFile(filepath.Join(dir, ".build/check.json"))
	if err != nil || string(results) == stale || !strings.Contains(string(results), `"Action":"start"`) {
		t.Errorf("make %s did not write its results: %v\n%s", target, err, results)
	}
	return out
}

// requireFailure checks that the target fails and prints each of want.
func requireFailure(t *testing.T, dir, target string, want ...string) {
	t.Helper()
	out, err := makeTarget(t, dir, target)
	if err == nil {
		t.Fatalf("make %s passed:\n%s", target, out)
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("make %s did not print %q:\n%s", target, w, out)
		}
	}
}

func TestCheckFailsOnUngroupedParametersAndUnclothedReturns(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-14/3")

	const params = `package fix

// Add returns the sum.
func Add(PARAMS) int { return a + b }
`
	const returns = `package fix

// Pair returns two numbers.
func Pair() (a, b int) {
	a, b = 1, 2
	RETURN
}
`
	dir := bare(t, map[string]string{
		"fix/doc.go":     "// Package fix is a fixture.\npackage fix\n",
		"fix/params.go":  strings.Replace(params, "PARAMS", "a int, b int", 1),
		"fix/returns.go": strings.Replace(returns, "RETURN", "return", 1),
	})
	requireFailure(t, dir, "fmt-check", "fix/params.go", "fix/returns.go")

	write(t, dir, "fix/params.go", strings.Replace(params, "PARAMS", "a, b int", 1))
	write(t, dir, "fix/returns.go", strings.Replace(returns, "RETURN", "return a, b", 1))
	if out, err := makeTarget(t, dir, "fmt-check"); err != nil {
		t.Errorf("make fmt-check: %v\n%s", err, out)
	}
}

func TestCheckFailsOnAFileForTheOtherPlatform(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-12/1")

	other := otherOS()
	const broken = "package fix\n\nvar _ int = \"not an int\"\n"
	dir := bare(t, map[string]string{"fix/fix.go": "// Package fix is a fixture.\npackage fix\n"})
	// go build reads no test file, and each command stops those after it, so
	// each kind of file is tried alone. The file with the live tag for this
	// platform is in no build of make test.
	for _, c := range []struct{ target, name, content string }{
		{"cross", "fix/fix_" + other + ".go", broken},
		{"cross", "fix/fix_" + other + "_test.go", broken},
		{"cross", "fix/fix_live_" + other + "_test.go", "//go:build live\n\n" + broken},
		{"vet", "fix/fix_live_test.go", "//go:build live\n\n" + broken},
	} {
		write(t, dir, c.name, c.content)
		requireFailure(t, dir, c.target, c.name)
		if err := os.Remove(filepath.Join(dir, c.name)); err != nil {
			t.Fatal(err)
		}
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
	out := requirePass(t, dir, "test")
	if !strings.Contains(out, "did not call testutil.Slow:\n  github.com/noonat/ratchet/fix.TestUnmarked ") {
		t.Errorf("make check did not list the unmarked test:\n%s", out)
	}
	if strings.Contains(out, "TestMarked") {
		t.Errorf("make check listed the marked test:\n%s", out)
	}

	short := exec.CommandContext(t.Context(), "go", "test", "-race", "-short", "-v", "-run=TestMarked", "./fix")
	short.Dir = dir
	output, err := short.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "--- SKIP: TestMarked") {
		t.Errorf("go test -short did not skip the marked test: %v\n%s", err, output)
	}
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
	requirePass(t, dir, "test")
	if out := requirePass(t, dir, "test"); strings.Contains(out, "(cached)") {
		t.Errorf("make test reused a test result:\n%s", out)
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
	write(t, dir, "internal/conventions/cmd/report/main.go", `// Command report fails.
package main

import "os"

func main() { os.Exit(1) }
`)
	write(t, dir, "internal/conventions/cmd/report/report.go", "package main\n")
	requireFailure(t, dir, "test", "go test -race")
}

func TestCheckFailsOnALintFinding(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	const source = `package fix

import "os"

// Leave ignores an error, which only the linter reports.
func Leave() { os.Chdir(".") }
`
	dir := bare(t, map[string]string{
		"fix/doc.go":   "// Package fix is a fixture.\npackage fix\n",
		"fix/leave.go": source,
	})
	requireFailure(t, dir, "lint", "errcheck")

	// Only a build with the live tag has this file.
	if err := os.Remove(filepath.Join(dir, "fix/leave.go")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "fix/live.go", "//go:build live\n\n"+source)
	requireFailure(t, dir, "lint", "errcheck", "fix/live.go")
}

func TestCheckFailsOnAFailingTestAndADataRace(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, map[string]string{
		"broken/broken_test.go": `package broken

import "testing"

func TestBroken(t *testing.T) {
	t.Parallel()
	t.Error("the fixture's failure")
}
`,
		"race/race_test.go": `package race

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
`,
	})
	requireFailure(t, dir, "test", "the fixture's failure", "--- FAIL: TestBroken", "DATA RACE", "--- FAIL: TestRace")
}
