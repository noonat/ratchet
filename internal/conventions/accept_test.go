package conventions_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// claiming is a test file of a fixture with one test that claims a criterion
// and then runs body.
func claiming(criterion, body string) string {
	return `package fix

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestClaim(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "` + criterion + `")
` + body + `}
`
}

// makeTarget runs make with the arguments in the fixture.
func makeTarget(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return makeTargetIn(t, dir, []string{"GOFLAGS=-buildvcs=false"}, args...)
}

// makeTargetIn also sets variables of the environment.
func makeTargetIn(t *testing.T, dir string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "make", args...)
	cmd.Dir = dir
	cmd.Env = testutil.MakeEnv(env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestCheckFailsOnAClaimOfNoCriterion(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-19/3")

	dir := fixture(t, map[string]string{
		"fix/fix_test.go":  claiming("GATE-7/99", ""),
		"fix/twin_test.go": "package fix_test\n\nimport \"testing\"\n\nfunc TestClaim(t *testing.T) {\n\tt.Parallel()\n}\n",
	})
	write(t, dir, "internal/conventions/evidence.txt", "GATE-7/98 open no such criterion\n")
	requireFailure(t, dir, "names", "fix.TestClaim claims GATE-7/99, which is not in the documents",
		"internal/conventions/evidence.txt:1: GATE-7/98 is not a criterion",
		"TestClaim is declared in this folder already")
}

// The hash is taken before the tests start, so results do not count for source
// that changed while they ran.
func TestMakeAcceptRefusesResultsOfSourceThatChangedDuringTheTests(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-19/5")

	dir := fixture(t, map[string]string{"fix/fix_test.go": strings.Replace(
		claiming("ENG-1/2", "\tif err := os.WriteFile(\"written.txt\", nil, 0o644); err != nil {\n\t\tt.Fatal(err)\n\t}\n"),
		"import (\n", "import (\n\t\"os\"\n", 1)})
	if out, err := makeTarget(t, dir, "test"); err != nil {
		t.Fatalf("make test: %v\n%s", err, out)
	}
	only := filepath.Join(t.TempDir(), "only")
	write(t, filepath.Dir(only), "only", "ENG-1/2\n")
	out, err := makeTarget(t, dir, "accept", "ONLY="+only)
	if err == nil || !strings.Contains(out, "the source changed since make check ran") {
		t.Errorf("make accept: %v\n%s", err, out)
	}
}

// requireCheck runs make check, and checks that it echoes each command in order
// and replaces the results of an earlier run.
func requireCheck(t *testing.T, dir string) {
	t.Helper()
	out := requirePass(t, dir, "check")
	rest, other := out, "GOOS="+otherOS()+" "
	for _, command := range []string{
		" fmt --diff", " run ./...", " run --build-tags=live ./...",
		"go vet ./...", "go vet -tags=live ./...",
		other + "go build -o /dev/null ./...", other + "go vet ./...", other + "go vet -tags=live ./...",
		"go run ./internal/conventions/cmd/accept names", "go test -race", "make check took ",
	} {
		var found bool
		if _, rest, found = strings.Cut(rest, command); !found {
			t.Errorf("make check did not print %q, or not in this order:\n%s", command, out)
			return
		}
	}
}

// The results that make accept reads here are those of a real make check.
func TestMakeAcceptReadsTheResultsOfMakeCheck(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-19/1")
	testutil.Covers(t, "ENG-19/5")

	dir := fixture(t, map[string]string{
		"fix/fix_test.go":   claiming("ENG-1/2", ""),
		"skip/skip_test.go": claiming("ENG-3/1", "\tt.Skip(\"the fixture's skip\")\n"),
	})
	// This is the one whole make check of the real commands that passes.
	requireCheck(t, dir)

	// The files for ONLY are outside the module, where they are not source.
	outside := t.TempDir()
	write(t, outside, "passed", "ENG-1/2\n")
	write(t, outside, "skipped", "ENG-3/1\n")
	only := func(name string) string { return "ONLY=" + filepath.Join(outside, name) }

	if out, err := makeTarget(t, dir, "accept", only("passed")); err != nil {
		t.Errorf("make accept: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"accept"}, {"accept", only("skipped")}} {
		out, err := makeTarget(t, dir, args...)
		if err == nil || !strings.Contains(out, "ENG-3/1: github.com/noonat/ratchet/skip.TestClaim was skipped") {
			t.Errorf("make %v: %v\n%s", args, err, out)
		}
	}
	if out, err := makeTarget(t, dir, "accept", "ONLY="); err == nil || !strings.Contains(out, "reading the file of ONLY") {
		t.Errorf("make accept ONLY= passed: %v\n%s", err, out)
	}

	// An ONLY of the environment does not narrow the check.
	env := []string{"GOFLAGS=-buildvcs=false", "ONLY=" + filepath.Join(outside, "passed")}
	if out, err := makeTargetIn(t, dir, env, "accept"); err == nil || !strings.Contains(out, "ENG-3/1: ") {
		t.Errorf("make accept with ONLY in the environment: %v\n%s", err, out)
	}

	// A LIVE in the environment stops make check-live before any test runs. It
	// is not ignored, which would run every program's tests.
	env = []string{"GOFLAGS=-buildvcs=false", "LIVE=claude"}
	refused, err := makeTargetIn(t, dir, env, "check-live")
	if err == nil || !strings.Contains(refused, "write make check-live LIVE=claude") || strings.Contains(refused, "go test") {
		t.Errorf("make check-live with LIVE in the environment: %v\n%s", err, refused)
	}

	// make check-live with no live test passes, writes a file for each program
	// and leaves the results of make check as they are.
	before, err := os.ReadFile(filepath.Join(dir, ".build/check.json"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := makeTarget(t, dir, "check-live"); err != nil {
		t.Fatalf("make check-live: %v\n%s", err, out)
	}
	for _, program := range []string{"claude", "podman", "ollama", "eyeball"} {
		if _, err := os.Stat(filepath.Join(dir, ".build/live-"+program+".json")); err != nil {
			t.Error(err)
		}
	}
	if after, err := os.ReadFile(filepath.Join(dir, ".build/check.json")); err != nil || string(after) != string(before) {
		t.Errorf("make check-live changed the results of make check: %v", err)
	}
	if out, err := makeTarget(t, dir, "accept", only("passed")); err != nil {
		t.Errorf("make accept after make check-live: %v\n%s", err, out)
	}

	write(t, dir, "fix/added.go", "package fix\n")
	out, err := makeTarget(t, dir, "accept", only("passed"))
	if err == nil || !strings.Contains(out, "the source changed since make check ran") {
		t.Errorf("make accept after a change: %v\n%s", err, out)
	}
}

// A program's live results stay when another program's tests run.
func TestMakeCheckLiveRunsOneProgramsTests(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	live := func(program, criterion string) string {
		return "//go:build live\n\n" + strings.Replace(claiming(criterion, ""), "TestClaim", "TestLive"+program, 1)
	}
	dir := fixture(t, map[string]string{
		"fix/doc.go":           "// Package fix is a fixture.\npackage fix\n",
		"fix/claude_test.go":   live("Claude", "ENG-1/2"),
		"other/doc.go":         "// Package other is a fixture.\npackage other\n",
		"other/podman_test.go": strings.Replace(live("Podman", "ENG-3/1"), "package fix", "package other", 1),
		"failing/doc.go":       "// Package failing is a fixture.\npackage failing\n",
		"failing/eyeball_test.go": strings.Replace(strings.Replace(
			live("Eyeball", "ENG-3/3"), "package fix", "package failing", 1),
			"}\n", "\tt.Error(\"the live failure\")\n}\n", 1),
		"plain/plain_test.go": claiming("ENG-3/2", ""),
	})
	// make test is the part of make check that writes the results.
	if out, err := makeTarget(t, dir, "test"); err != nil {
		t.Fatalf("make test: %v\n%s", err, out)
	}
	outside := t.TempDir()
	write(t, outside, "both", "ENG-1/2\nENG-3/1\n")
	both := "ONLY=" + filepath.Join(outside, "both")

	for _, program := range []string{"claude", "podman"} {
		out, err := makeTarget(t, dir, "check-live", "LIVE="+program)
		if err != nil {
			t.Fatalf("make check-live LIVE=%s: %v\n%s", program, err, out)
		}
		// Only the live tests of the program are selected.
		if strings.Count(out, "-run '") != 1 {
			t.Errorf("LIVE=%s ran more than one program:\n%s", program, out)
		}
	}
	if out, err := makeTarget(t, dir, "accept", both); err != nil {
		t.Errorf("make accept: %v\n%s", err, out)
	}
	content, err := os.ReadFile(filepath.Join(dir, ".build/live-claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	for test, want := range map[string]bool{"TestLiveClaude": true, "TestLivePodman": false, "TestClaim": false} {
		if got := strings.Contains(string(content), `"Test":"`+test+`"`); got != want {
			t.Errorf("live-claude.json has %s: %v, want %v", test, got, want)
		}
	}
	if out, err := makeTarget(t, dir, "check-live", "LIVE=docker"); err == nil || !strings.Contains(out, `not "docker"`) {
		t.Errorf("make check-live LIVE=docker: %v\n%s", err, out)
	}
	out, err := makeTarget(t, dir, "check-live", "LIVE=eyeball")
	if err == nil || !strings.Contains(out, "the live failure") {
		t.Errorf("make check-live with a failing test: %v\n%s", err, out)
	}
}
