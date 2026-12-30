package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// testdata returns a file of the testdata folder, which the go command does not
// read.
func testdata(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

const module = "example.com/m"

// put writes each file under the folder.
func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// testFile is a test file whose functions each claim one criterion, given as
// name and criterion.
func testFile(tag string, claims ...string) string {
	var b strings.Builder
	b.WriteString(tag + "package p\n\nimport (\n\t\"testing\"\n\n\ttu \"" + module + "/internal/testutil\"\n)\n")
	for i := 0; i < len(claims); i += 2 {
		b.WriteString("\nfunc " + claims[i] + "(t *testing.T) { tu.Covers(t, \"" + claims[i+1] + "\") }\n")
	}
	return b.String()
}

// module makes a module with the document, two claiming tests and the files.
func newModule(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	put(t, dir, map[string]string{
		"go.mod":       "module " + module + "\n",
		"docs/plan.md": testdata(t, "plan.md"),
		evidenceFile:   "AA-3/1 2026-01-02, Linux: it printed ok.\n\nAA-3/2 open nobody has tried it\n",
		"p/p_test.go":  testFile("", "TestOne", "AA-1/1", "TestTwo", "AA-1/2"),
	})
	put(t, dir, files)
	return dir
}

// ran is one test's events in a results file.
type ran struct {
	test   string
	action action
	claims []string
	// logs are other lines the test printed.
	logs []string
}

// record writes a results file for the module's current source, with the given
// tests of package p and the package's own action.
func record(t *testing.T, dir, name string, pkgAction action, tests ...ran) {
	t.Helper()
	first, err := sourceLine(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(first + "# a line of the build, which is not an event\n")
	add := func(e event) {
		encoded, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(encoded, '\n'))
	}
	for _, r := range tests {
		add(event{Action: "run", Package: module + "/p", Test: r.test})
		for i, id := range r.claims {
			add(event{Action: "output", Package: module + "/p", Test: r.test, Output: "    p_test.go:" + strconv.Itoa(i+1) + ": testutil.Covers: " + id + "\n"})
		}
		for _, output := range r.logs {
			add(event{Action: "output", Package: module + "/p", Test: r.test, Output: output})
		}
		if r.action != "" {
			add(event{Action: r.action, Package: module + "/p", Test: r.test})
		}
	}
	if pkgAction != "" {
		add(event{Action: pkgAction, Package: module + "/p"})
	}
	put(t, dir, map[string]string{filepath.Join(buildDir, name): b.String()})
}

func pass(test string, claims ...string) ran {
	return ran{test: test, action: "pass", claims: claims}
}

// onlyFile writes a file for ONLY outside the module, where it does not change
// the source.
func onlyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "only.txt")
	put(t, filepath.Dir(path), map[string]string{"only.txt": content})
	return path
}

func accept(dir string, args ...string) (string, string) {
	var out strings.Builder
	message := ""
	if err := run(dir, append([]string{"check"}, args...), &out); err != nil {
		message = err.Error()
	}
	return out.String(), message
}

func TestCriteriaOfEachShape(t *testing.T) {
	t.Parallel()

	dir := newModule(t, map[string]string{"docs/more.md": "### BB-12. Another document\n\n**Acceptance.** x\n"})
	got, err := readCriteria(dir)
	want := []string{"BB-12/1", "AA-1/1", "AA-1/2", "AA-1/3", "AA-2/1", "AA-3/1", "AA-3/2", "AA-4/1", "AA-4/2"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("criteria %v, %v, want %v", got, err, want)
	}
}

func TestTheDocumentsHaveCriteria(t *testing.T) {
	t.Parallel()

	criteria, err := readCriteria("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	// The floor fails a pattern that matches less than it did (ENG-10).
	if len(criteria) < 600 {
		t.Errorf("found %d criteria", len(criteria))
	}
	// ENG-19 has six items, ENG-4 one paragraph, and FMT-4 a lead-in and four
	// items.
	for _, id := range []string{"ENG-19/6", "ENG-4/1", "FMT-4/4"} {
		if !slices.Contains(criteria, id) {
			t.Errorf("%s is missing", id)
		}
	}
	for _, id := range []string{"ENG-19/7", "ENG-4/2", "FMT-4/5"} {
		if slices.Contains(criteria, id) {
			t.Errorf("%s is not in the documents", id)
		}
	}
}

func TestDocumentFaults(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		document string
		want     string
	}{
		"no acceptance": {
			document: "### AA-1. x\n\n**Reason.** y\n\n### AA-2. z\n\n**Acceptance.** a\n",
			want:     "no Acceptance section: AA-1",
		},
		"twice": {
			document: "### AA-1. x\n\n**Acceptance.** a\n\n### AA-1. y\n",
			want:     "AA-1 is defined twice",
		},
		"nothing": {
			document: "# Only prose\n",
			want:     "no criteria found in docs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			put(t, dir, map[string]string{"docs/a.md": tt.document})
			if _, err := readCriteria(dir); err == nil || err.Error() != tt.want {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}

func TestAccept(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-19/1")

	one, two := pass("TestOne", "AA-1/1"), pass("TestTwo", "AA-1/2")
	const first, both = "AA-1/1\n", "AA-1/1 evidence\n\nAA-1/2\n"
	const notRunText = "did not run, or did not reach its claim"
	const skippedText, failedText = "was skipped, or has a subtest that was", "failed, or its package did"
	name := func(test, what string) string { return "AA-1/1: " + module + "/p." + test + " " + what }
	tests := []struct {
		name  string
		tests []ran
		pkg   action
		// why is what is said of AA-1/1, and empty when it is proven.
		why string
	}{
		{
			name:  "passed",
			tests: []ran{one, two},
			pkg:   "pass",
		},
		{
			name: "skipped",
			tests: []ran{{
				test:   "TestOne",
				action: "skip",
				claims: []string{"AA-1/1"},
			}, two},
			pkg: "pass",
			why: name("TestOne", skippedText),
		},
		{
			name: "skipped before the claim",
			tests: []ran{{
				test:   "TestOne",
				action: "skip",
			}, two},
			pkg: "pass",
			why: name("TestOne", skippedText),
		},
		{
			name: "failed",
			tests: []ran{{
				test:   "TestOne",
				action: "fail",
				claims: []string{"AA-1/1"},
			}, two},
			pkg: "fail",
			why: name("TestOne", failedText),
		},
		{
			name: "failed before the claim",
			tests: []ran{{
				test:   "TestOne",
				action: "fail",
			}, two},
			pkg: "fail",
			why: name("TestOne", failedText),
		},
		{
			name:  "not run",
			tests: []ran{two},
			pkg:   "pass",
			why:   name("TestOne", notRunText),
		},
		{
			name:  "claim not reached",
			tests: []ran{pass("TestOne"), two},
			pkg:   "pass",
			why:   name("TestOne", notRunText),
		},
		{
			name:  "another test logged it",
			tests: []ran{pass("TestOther", "AA-1/1"), two},
			pkg:   "pass",
			why:   name("TestOne", notRunText),
		},
		{
			name:  "a test whose name it begins",
			tests: []ran{pass("TestOneMore", "AA-1/1"), two},
			pkg:   "pass",
			why:   name("TestOne", notRunText),
		},
		{
			name:  "a test whose name it begins logged it",
			tests: []ran{pass("TestOne"), pass("TestOneMore", "AA-1/1"), two},
			pkg:   "pass",
			why:   name("TestOne", notRunText),
		},
		{
			name:  "logged another criterion",
			tests: []ran{pass("TestOne", "AA-2/1"), two},
			pkg:   "pass",
			why:   name("TestOne", notRunText),
		},
		{
			name: "printed the words in another line",
			tests: []ran{{
				test:   "TestOne",
				action: "pass",
				logs: []string{
					"    p_test.go:3: expected testutil.Covers: AA-1/1\n", "testutil.Covers: AA-1/1\n",
				},
			}, two},
			pkg: "pass",
			why: name("TestOne", notRunText),
		},
		{
			name: "not finished",
			tests: []ran{{
				test:   "TestOne",
				action: "",
				claims: []string{"AA-1/1"},
			}, two},
			pkg: "pass",
			why: name("TestOne", "did not finish"),
		},
		{
			name:  "the package failed",
			tests: []ran{one, two},
			pkg:   "fail",
			why:   name("TestOne", failedText),
		},
		{
			name: "a subtest was skipped",
			tests: []ran{one, {
				test:   "TestOne/a/b",
				action: "skip",
			}, two},
			pkg: "pass",
			why: name("TestOne", skippedText),
		},
		{
			name:  "claimed in a subtest",
			tests: []ran{pass("TestOne"), pass("TestOne/a", "AA-1/1"), two},
			pkg:   "pass",
		},
		{
			name: "claimed in a subtest beside a skipped one",
			tests: []ran{pass("TestOne"), pass("TestOne/a", "AA-1/1"), {
				test:   "TestOne/b",
				action: "skip",
			}, two},
			pkg: "pass",
		},
		{
			name: "the test above a claiming subtest failed",
			tests: []ran{{
				test:   "TestOne",
				action: "fail",
			}, pass("TestOne/a", "AA-1/1"), two},
			pkg: "pass",
			why: name("TestOne", failedText),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := newModule(t, nil)
			record(t, dir, "check.json", tt.pkg, tt.tests...)
			// With ONLY the one criterion is checked, and without it all of them.
			for _, only := range []bool{true, false} {
				var args []string
				if only {
					args = []string{"-only", onlyFile(t, first)}
				}
				out, message := accept(dir, args...)
				if tt.why != "" && !strings.Contains(out, tt.why+"\n") {
					t.Errorf("only %v: no line %q in:\n%s", only, tt.why, out)
				}
				if tt.why == "" && strings.Contains(out, "AA-1/1:") {
					t.Errorf("only %v: AA-1/1 is named:\n%s", only, out)
				}
				if only && (message == "") != (tt.why == "") {
					t.Errorf("error %q with why %q", message, tt.why)
				}
			}
		})
	}
	t.Run("the summary and the unclaimed", func(t *testing.T) {
		t.Parallel()
		dir := newModule(t, nil)
		record(t, dir, "check.json", "pass", one, two)
		out, message := accept(dir)
		want := "open AA-3/2: nobody has tried it\n" +
			"AA-1/3: no test claims it, and it has no line in internal/conventions/evidence.txt\n" +
			"AA-2/1: no test claims it, and it has no line in internal/conventions/evidence.txt\n" +
			"AA-4/1: no test claims it, and it has no line in internal/conventions/evidence.txt\n" +
			"AA-4/2: no test claims it, and it has no line in internal/conventions/evidence.txt\n" +
			"8 criteria: 2 by a passing test, 1 by a line of evidence, 1 open, 4 not proven\n"
		if out != want || message != "4 of 8 criteria are not proven" {
			t.Errorf("error %q, output:\n%s\nwant:\n%s", message, out, want)
		}
		out, message = accept(dir, "-only", onlyFile(t, both))
		if message != "" || out != "2 criteria: 2 by a passing test, 0 by a line of evidence, 0 open, 0 not proven\n" {
			t.Errorf("error %q, output:\n%s", message, out)
		}
	})
}

func TestOpenCriteriaArePrintedAndDoNotFail(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-19/6")

	dir := newModule(t, nil)
	record(t, dir, "check.json", "pass", pass("TestOne", "AA-1/1"), pass("TestTwo", "AA-1/2"))
	out, message := accept(dir, "-only", onlyFile(t, "AA-3/2\n"))
	want := "open AA-3/2: nobody has tried it\n1 criteria: 0 by a passing test, 0 by a line of evidence, 1 open, 0 not proven\n"
	if message != "" || out != want {
		t.Errorf("error %q, output:\n%s\nwant:\n%s", message, out, want)
	}
}

func TestAFailedClaimOutranksALineOfEvidence(t *testing.T) {
	t.Parallel()

	for _, evidence := range []string{"AA-1/1 2026-01-02, done", "AA-1/1 open later"} {
		dir := newModule(t, map[string]string{evidenceFile: evidence + "\n"})
		record(t, dir, "check.json", "fail", ran{test: "TestOne", action: "fail"})
		if out, message := accept(dir, "-only", onlyFile(t, "AA-1/1\n")); message == "" {
			t.Errorf("%q: passed:\n%s", evidence, out)
		}
	}
}

func TestAFailedClaimOutranksAPassingOne(t *testing.T) {
	t.Parallel()

	// Two tests claim AA-1/1, and either file is read first.
	for _, failing := range []string{"TestOne", "TestLiveClaude"} {
		dir := newModule(t, map[string]string{"p/live_test.go": testFile("//go:build live\n\n", "TestLiveClaude", "AA-1/1")})
		end := func(test string) ran {
			if test == failing {
				return ran{test: test, action: "fail", claims: []string{"AA-1/1"}}
			}
			return pass(test, "AA-1/1")
		}
		record(t, dir, "check.json", end("TestOne").action, end("TestOne"))
		record(t, dir, "live-claude.json", end("TestLiveClaude").action, end("TestLiveClaude"))
		out, message := accept(dir, "-only", onlyFile(t, "AA-1/1\n"))
		if message == "" || !strings.Contains(out, "."+failing+" failed") {
			t.Errorf("%s failed, and error %q:\n%s", failing, message, out)
		}
	}
}

func TestOnly(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-19/4")

	dir := newModule(t, nil)
	record(t, dir, "check.json", "pass", pass("TestOne", "AA-1/1"), pass("TestTwo", "AA-1/2"))
	missing := filepath.Join(t.TempDir(), "missing")
	empty, unknown, prose := onlyFile(t, "\n \n"), onlyFile(t, "AA-1/1\nAA-1/9\n"), onlyFile(t, "# AA-1/1\n")
	for path, want := range map[string]string{
		missing: "reading the file of ONLY: open " + missing + ": no such file or directory",
		"":      "reading the file of ONLY: open : no such file or directory",
		empty:   empty + " names no criterion",
		unknown: unknown + ":2: AA-1/9 is not in the documents",
		prose:   prose + `:1: "#" is not a criterion`,
	} {
		if _, message := accept(dir, "-only", path); message != want {
			t.Errorf("error %q, want %q", message, want)
		}
	}
	// Only the file's criteria are checked: the others have nothing.
	if out, message := accept(dir, "-only", onlyFile(t, "AA-1/2\nAA-1/2 again\n")); message != "" || !strings.HasPrefix(out, "1 criteria: ") {
		t.Errorf("error %q, output:\n%s", message, out)
	}
}

func TestResultsOfOtherSourceAreRefused(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-19/5")

	const changed = "the source changed since make check ran, so its results are refused: run make check"
	one := pass("TestOne", "AA-1/1")
	// Each is a kind of file that a test can read.
	for _, name := range []string{
		"p/p.go", "docs/plan.md", evidenceFile, "Makefile", ".golangci.yml", ".github/workflows/check.yml",
		"p/testdata/in.txt", "go.sum", ".gitignore",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := newModule(t, map[string]string{name: fileContent(t, name)})
			record(t, dir, "check.json", "pass", one)
			only := onlyFile(t, "AA-1/1\n")
			if _, message := accept(dir, "-only", only); message != "" {
				t.Fatalf("before the change: %s", message)
			}
			put(t, dir, map[string]string{name: fileContent(t, name) + "\n"})
			if _, message := accept(dir, "-only", only); message != changed {
				t.Errorf("after the change: error %q, want %q", message, changed)
			}
		})
	}
	t.Run("what is not source", func(t *testing.T) {
		t.Parallel()
		dir := newModule(t, nil)
		record(t, dir, "check.json", "pass", one)
		put(t, dir, map[string]string{
			".git/HEAD": "x", ".build/other": "x", ".claude/settings.local.json": "x", ".commit-draft": "x",
		})
		if _, message := accept(dir, "-only", onlyFile(t, "AA-1/1\n")); message != "" {
			t.Error(message)
		}
	})
	t.Run("a symlink's target", func(t *testing.T) {
		t.Parallel()
		dir := newModule(t, map[string]string{"a": "x", "b": "x"})
		link := filepath.Join(dir, "link")
		if err := os.Symlink("a", link); err != nil {
			t.Fatal(err)
		}
		record(t, dir, "check.json", "pass", one)
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("b", link); err != nil {
			t.Fatal(err)
		}
		if _, message := accept(dir); message != changed {
			t.Errorf("error %q", message)
		}
	})
	t.Run("a renamed file", func(t *testing.T) {
		t.Parallel()
		dir := newModule(t, map[string]string{"a": "x"})
		record(t, dir, "check.json", "pass", one)
		if err := os.Rename(filepath.Join(dir, "a"), filepath.Join(dir, "b")); err != nil {
			t.Fatal(err)
		}
		if _, message := accept(dir); message != changed {
			t.Errorf("error %q", message)
		}
	})
	t.Run("no results", func(t *testing.T) {
		t.Parallel()
		if _, message := accept(newModule(t, nil)); message != "there are no test results: run make check" {
			t.Errorf("error %q", message)
		}
	})
	t.Run("results with no source line", func(t *testing.T) {
		t.Parallel()
		dir := newModule(t, map[string]string{".build/check.json": `{"Action":"pass","Package":"p"}` + "\n"})
		if _, message := accept(dir); message != changed {
			t.Errorf("error %q", message)
		}
	})
}

// fileContent keeps the files that accept parses valid.
func fileContent(t *testing.T, name string) string {
	t.Helper()
	switch name {
	case "docs/plan.md":
		return testdata(t, "plan.md")
	case evidenceFile:
		return "AA-3/1 2026-01-02, done\n"
	case "p/p.go":
		return "package p\n"
	}
	return "content\n"
}

func TestIncompleteResultsAreRefused(t *testing.T) {
	t.Parallel()

	const incomplete = "the results of make check are incomplete: run make check"
	one, two := pass("TestOne", "AA-1/1"), pass("TestTwo", "AA-1/2")
	only := onlyFile(t, "AA-3/1\n")

	// Each of these needs only its line of evidence, so only the results can
	// stop it.
	dir := newModule(t, nil)
	record(t, dir, "check.json", "", one, two)
	if _, message := accept(dir, "-only", only); message != incomplete {
		t.Errorf("a package with no end: error %q", message)
	}
	record(t, dir, "check.json", "")
	if _, message := accept(dir, "-only", only); message != incomplete {
		t.Errorf("no package: error %q", message)
	}

	// One package ended and another had only started when the file was cut.
	record(t, dir, "check.json", "pass", one, two)
	whole, err := os.ReadFile(filepath.Join(dir, buildDir, "check.json"))
	if err != nil {
		t.Fatal(err)
	}
	started := `{"Action":"start","Package":"` + module + `/q"}` + "\n"
	put(t, dir, map[string]string{filepath.Join(buildDir, "check.json"): string(whole) + started})
	if _, message := accept(dir, "-only", only); message != incomplete {
		t.Errorf("a second package with no end: error %q", message)
	}

	record(t, dir, "check.json", "pass", one, two)
	record(t, dir, "live-claude.json", "", pass("TestOne", "AA-1/1"))
	const refused = "refused .build/live-claude.json: it is incomplete\n"
	if out, message := accept(dir, "-only", only); message != "" || !strings.Contains(out, refused) {
		t.Errorf("error %q, output:\n%s", message, out)
	}
}

func TestAFailureInMakeCheckFailsAccept(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-19/1")

	const failure = "make check's results hold a failed test or package: run make check"
	// Each of these needs only its line of evidence.
	only := onlyFile(t, "AA-3/1\n")

	// Nothing claims a criterion in the test that failed.
	dir := newModule(t, nil)
	record(t, dir, "check.json", "pass", ran{test: "TestOther", action: "fail"})
	out, message := accept(dir, "-only", only)
	if message != failure || !strings.Contains(out, "failed in make check: "+module+"/p.TestOther\n") {
		t.Errorf("a failed test: error %q, output:\n%s", message, out)
	}
	record(t, dir, "check.json", "fail")
	out, message = accept(dir, "-only", only)
	if message != failure || !strings.Contains(out, "failed in make check: "+module+"/p\n") {
		t.Errorf("a failed package: error %q, output:\n%s", message, out)
	}
	// A live run that failed is no result of make check.
	record(t, dir, "check.json", "pass")
	record(t, dir, "live-claude.json", "fail", ran{test: "TestOther", action: "fail"})
	if out, message := accept(dir, "-only", only); message != "" {
		t.Errorf("a failed live run: error %q, output:\n%s", message, out)
	}
}

func TestAPackageThatDidNotCompileIsNotCoveredByALine(t *testing.T) {
	t.Parallel()

	// AA-3/1 has a line of evidence, and here a claim as well.
	files := map[string]string{"p/live_test.go": testFile("//go:build live\n\n", "TestLiveClaude", "AA-3/1")}
	only := onlyFile(t, "AA-3/1\n")
	dir := newModule(t, files)
	record(t, dir, "check.json", "pass")
	if out, message := accept(dir, "-only", only); message != "" {
		t.Errorf("before a live run: error %q, output:\n%s", message, out)
	}
	record(t, dir, "live-claude.json", "fail")
	out, message := accept(dir, "-only", only)
	const why = "AA-3/1: " + module + "/p.TestLiveClaude failed, or its package did\n"
	if message != "1 of 1 criteria are not proven" || !strings.Contains(out, why) {
		t.Errorf("error %q, output:\n%s", message, out)
	}

	// A claim that passed in another run is not undone by the package that did
	// not compile in this one.
	dir = newModule(t, map[string]string{"p/a_test.go": testFile("", "TestElsewhere", "AA-3/1")})
	record(t, dir, "check.json", "pass", pass("TestElsewhere", "AA-3/1"))
	record(t, dir, "live-claude.json", "fail")
	if out, message := accept(dir, "-only", only); message != "" {
		t.Errorf("error %q, output:\n%s", message, out)
	}
}

func TestLiveResults(t *testing.T) {
	t.Parallel()

	live := map[string]string{"p/live_test.go": testFile("//go:build live\n\n", "TestLivePodman", "AA-2/1")}
	only := onlyFile(t, "AA-2/1\n")

	dir := newModule(t, live)
	record(t, dir, "check.json", "pass")
	if out, message := accept(dir, "-only", only); message == "" {
		t.Errorf("passed with no live results:\n%s", out)
	}
	record(t, dir, "live-podman.json", "pass", pass("TestLivePodman", "AA-2/1"))
	// Another program's results do not replace these.
	record(t, dir, "live-claude.json", "pass")
	if out, message := accept(dir, "-only", only); message != "" {
		t.Errorf("error %q:\n%s", message, out)
	}

	// An old live file is left out, and does not stop a check that needs none
	// of it.
	put(t, dir, map[string]string{"p/new.go": "package p\n"})
	record(t, dir, "check.json", "pass", pass("TestOne", "AA-1/1"))
	const refused = "refused .build/live-podman.json: the source changed since it ran\n"
	out, message := accept(dir, "-only", only)
	if message == "" || !strings.Contains(out, refused) {
		t.Errorf("error %q, output:\n%s", message, out)
	}
	if out, message := accept(dir, "-only", onlyFile(t, "AA-1/1\n")); message != "" || !strings.Contains(out, refused) {
		t.Errorf("error %q, output:\n%s", message, out)
	}
}

func TestSourceFaults(t *testing.T) {
	t.Parallel()

	const literal = "Covers is called in a test function, with a string literal"
	const dotted = "testutil is imported with a dot, which hides its Covers calls"
	const inPackage = "Covers is claimed from package testutil_test, as testutil.Covers"
	const already = "is declared in this folder already, at "
	twin := func(clause string) string { return clause + "\n\nfunc TestTwin(t *testing.T) {}\n" }
	const liveNamedSuffix = " is named as a live test, and its file does not need the live tag"
	for name, tt := range map[string]struct {
		file    string
		content string
		want    string
	}{
		"unknown claim": {
			file:    "p/a_test.go",
			content: testFile("", "TestA", "AA-1/99"),
			want:    module + "/p.TestA claims AA-1/99, which is not in the documents",
		},
		"unknown live claim": {
			file:    "p/a_darwin_test.go",
			content: testFile("//go:build live\n\n", "TestLiveClaude", "ZZ-1/1"),
			want:    module + "/p.TestLiveClaude claims ZZ-1/1, which is not in the documents",
		},
		"not a literal": {
			file:    "p/a_test.go",
			content: testdata(t, "not_literal/p/a_test.go"),
			want:    "p/a_test.go:11: " + literal,
		},
		"in a helper": {
			file:    "p/a_test.go",
			content: testdata(t, "in_helper/p/a_test.go"),
			want:    "p/a_test.go:9: " + literal,
		},
		"as a value": {
			file:    "p/a_test.go",
			content: testdata(t, "as_value/p/a_test.go"),
			want:    "p/a_test.go:9: " + literal,
		},
		"dot import": {
			file:    "p/a_test.go",
			content: testdata(t, "dot_import/p/a_test.go"),
			want:    "p/a_test.go:6: " + dotted,
		},
		"in package testutil": {
			file:    "internal/testutil/a_test.go",
			content: "package testutil\n\nfunc TestA(t *testing.T) { Covers(t, \"GATE-7/99\") }\n",
			want:    "internal/testutil/a_test.go:3: " + inPackage,
		},
		"exported as a value": {
			file:    "internal/testutil/export_test.go",
			content: "package testutil\n\nvar Claim = Covers\n",
			want:    "internal/testutil/export_test.go:3: " + inPackage,
		},
		"testutil outside a test": {
			file:    "internal/testutil/wrap.go",
			content: "package testutil\n\nimport \"testing\"\n\nfunc Wrap(t *testing.T) { Covers(t, \"GATE-7/99\") }\n",
			want:    "internal/testutil/wrap.go:5: " + inPackage,
		},
		"two names of the import": {
			file:    "p/a_test.go",
			content: testdata(t, "two_imports/p/a_test.go"),
			want:    module + "/p.TestA claims AA-1/98, which is not in the documents\n" + module + "/p.TestA claims AA-1/99, which is not in the documents",
		},
		"in parentheses": {
			file:    "p/a_test.go",
			content: testdata(t, "in_parentheses/p/a_test.go"),
			want:    "p/a_test.go:9: " + literal,
		},
		"twin packages": {
			file:    "p/a_test.go",
			content: twin("package p") + "func TestOne(t *testing.T) {}\n",
			want:    "p/p_test.go:9: TestOne " + already + "p/a_test.go:4",
		},
		"live name": {
			file:    "p/a_test.go",
			content: "package p\n\nfunc TestLiveEyeballX(t *testing.T) {}\n",
			want:    "p/a_test.go:3: TestLiveEyeballX" + liveNamedSuffix,
		},
		"live file": {
			file:    "p/a_test.go",
			content: "//go:build live\n\npackage p\n\nfunc TestPlain(t *testing.T) {}\n",
			want:    "p/a_test.go:5: TestPlain is a live test, so its name starts with TestLive and its program",
		},
		"unknown evidence": {
			file:    evidenceFile,
			content: "AA-1/99 open x\n",
			want:    evidenceFile + ":1: AA-1/99 is not a criterion of the documents",
		},
		"no reason": {
			file:    evidenceFile,
			content: "\nAA-1/1 open\n",
			want:    evidenceFile + ":2: AA-1/1 needs a date and a result, or open and a reason",
		},
		"no date": {
			file:    evidenceFile,
			content: "AA-1/1 it worked\n",
			want:    evidenceFile + ":1: AA-1/1 needs a date and a result, or open and a reason",
		},
		"a date alone": {
			file:    evidenceFile,
			content: "AA-1/1 2026-01-02\n",
			want:    evidenceFile + ":1: AA-1/1 needs a date and a result, or open and a reason",
		},
		"two lines": {
			file:    evidenceFile,
			content: "AA-1/1 open a\nAA-1/1 open b\n",
			want:    evidenceFile + ":2: AA-1/1 has a line already",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := newModule(t, map[string]string{tt.file: tt.content})
			if err := run(dir, []string{"names"}, io.Discard); err == nil || err.Error() != tt.want {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
	// Each pair is refused: an external test package, a build tag and two
	// platforms.
	for name, second := range map[string]struct {
		file   string
		clause string
	}{
		"external package": {
			file:   "p/b_test.go",
			clause: "package p_test",
		},
		"build tag": {
			file:   "p/b_test.go",
			clause: "//go:build !race\n\npackage p",
		},
		"platform": {
			file:   "p/a_darwin_test.go",
			clause: "package p",
		},
	} {
		t.Run("twins: "+name, func(t *testing.T) {
			t.Parallel()
			dir := newModule(t, map[string]string{"p/a_linux_test.go": twin("package p"), second.file: twin(second.clause)})
			err := run(dir, []string{"names"}, io.Discard)
			if err == nil || !strings.Contains(err.Error(), "TestTwin "+already) {
				t.Errorf("error %v", err)
			}
		})
	}
	t.Run("no fault", func(t *testing.T) {
		t.Parallel()
		dir := newModule(t, map[string]string{
			"p/a_test.go":          testdata(t, "no_fault/p/a_test.go"),
			"p/b_linux_test.go":    "package p\n\nfunc TestB(t *testing.T) {}\n",
			"p/c_test.go":          "//go:build !live\n\npackage p\n\nfunc TestC(t *testing.T) {}\n",
			"p/d_test.go":          "//go:build live\n\npackage p\n\nfunc TestMain(m *testing.M) {}\n\nfunc helper() {}\n",
			"p/testdata/e_test.go": testFile("", "TestE", "ZZ-1/1"),
			// The same name in another folder, and a field named Covers.
			"q/b_test.go":                   "package q\n\nfunc TestB(t *testing.T) {}\n",
			"internal/testutil/testutil.go": "package testutil\n\nfunc Covers() {}\n",
			"internal/testutil/f_test.go":   "package testutil\n\nfunc TestF(t *testing.T) { _ = report.Covers }\n",
		})
		if err := run(dir, []string{"names"}, io.Discard); err != nil {
			t.Error(err)
		}
	})
}

func TestPrograms(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"":       "claude:^TestLiveClaude\npodman:^TestLivePodman\nollama:^TestLiveOllama\neyeball:^TestLiveEyeball\n",
		"podman": "podman:^TestLivePodman\n",
	} {
		var out strings.Builder
		if err := run(".", []string{"programs", name}, &out); err != nil || out.String() != want {
			t.Errorf("programs %q = %q, %v, want %q", name, out.String(), err, want)
		}
	}
	for _, name := range []string{"docker", "../x", "claude podman"} {
		if err := run(".", []string{"programs", name}, io.Discard); err == nil {
			t.Errorf("programs %q passed", name)
		}
	}
}

func TestUnknownArguments(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{nil, {"x"}, {"check", "-only"}, {"check", "-x", "y"}, {"names", "x"}} {
		if err := run(".", args, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "usage: ") {
			t.Errorf("run(%q) = %v, want the usage", args, err)
		}
	}
}
