package cli

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
)

// locked takes every permission of a path away until the test ends.
func locked(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode().Perm()) })
}

// bad is a plan with one finding.
func bad(digit string, lines ...string) string {
	return front(digit, lines...) + "# Bad " + digit + "\n\n## Step\n\n- [?] a\n"
}

// Every path that is given ends as read, skipped by a rule, warned about or
// refused, with a scope and without one.
func TestHowAGivenPathEnds(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"x/bad.md":                bad("1"),
		"x/README.md":             "# Read me\n",
		"x/locked.md":             plain1("2"),
		"x/sub/locked/":           "",
		"x/sub/deep/bad.md":       bad("3"),
		"x/set/ratchet.json":      `{"version": 1, "nope": 1}`,
		"x/no/ratchet.json":       `{"version": 1}`,
		"x/shut/a.md":             plain1("4"),
		"x/gone/.gitkeep":         "",
		"x/clean/a.md":            plain1("5"),
		"x/clean/.hidden/bad.md":  bad("6"),
		"x/clean/nothing.txt":     "text",
		"x/clean/not-a-plan.md":   "text",
		"x/clean/sub/ratchet.txt": "text",
	}
	const read, quietly, warned, refused = "read", "skipped", "warned", "refused"
	tests := []struct {
		path string
		ends string
		// holds is in the finding, the warning or the refusal.
		holds string
	}{
		{
			path:  "x/bad.md",
			ends:  read,
			holds: "x/bad.md:",
		},
		{
			path:  "x/sub/deep",
			ends:  read,
			holds: "x/sub/deep/bad.md:",
		},
		{
			path:  "x/set/ratchet.json",
			ends:  read,
			holds: "x/set/ratchet.json:1: bad-settings",
		},
		{
			path:  "x/README.md",
			ends:  quietly,
			holds: "",
		},
		{
			path:  "x/clean",
			ends:  quietly,
			holds: "",
		},
		{
			path:  "x/clean/nothing.txt",
			ends:  quietly,
			holds: "",
		},
		{
			path:  "x/no/ratchet.json",
			ends:  refused,
			holds: "x/no/ratchet.json: cannot be read",
		},
		{
			path:  "x/missing.md",
			ends:  warned,
			holds: "x/missing.md: this path names no file or folder",
		},
		{
			path:  "x/bad.md/under",
			ends:  warned,
			holds: "this path names no file or folder",
		},
		{
			path:  "x/locked.md",
			ends:  refused,
			holds: "x/locked.md: cannot be read",
		},
		{
			path:  "x/sub/locked",
			ends:  refused,
			holds: "x/sub/locked: cannot be read",
		},
		{
			path:  "x/sub",
			ends:  refused,
			holds: "x/sub/locked: cannot be read",
		},
		{
			path:  "x/shut/a.md",
			ends:  refused,
			holds: "x/shut/a.md: cannot be read",
		},
		{
			path:  "x/dangling.md",
			ends:  refused,
			holds: "x/dangling.md: cannot be read: it is a link to a file that is not there",
		},
		{
			path:  "x/dangling/ratchet.json",
			ends:  refused,
			holds: "x/dangling/ratchet.json: cannot be read",
		},
		{
			path:  "x/dangling.txt",
			ends:  warned,
			holds: "this path names no file or folder",
		},
	}
	for name, settings := range map[string]string{"with a scope": `{"version": 1, "workspace": {"plans": ["x"]}}`, "with none": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, files)
			if settings != "" {
				put(t, root+"/ratchet.json", settings)
			}
			link(t, root+"/nowhere", root+"/x/dangling.md")
			link(t, root+"/nowhere", root+"/x/dangling.txt")
			if err := os.Mkdir(root+"/x/dangling", 0o755); err != nil {
				t.Fatal(err)
			}
			link(t, root+"/nowhere", root+"/x/dangling/ratchet.json")
			for _, path := range []string{"x/locked.md", "x/sub/locked", "x/shut", "x/no/ratchet.json"} {
				locked(t, root+"/"+path)
			}
			for _, tt := range tests {
				got := checked(t, root, root, nil, tt.path)
				ok := false
				switch tt.ends {
				case read:
					ok = got.code == 1 && strings.Contains(got.stdout, tt.holds)
				case quietly:
					ok = got.code == 0 && got.stdout == "" && !strings.Contains(got.stderr, tt.path)
				case warned:
					ok = got.code == 0 && got.stdout == "" && strings.Contains(got.stderr, "warning: ") &&
						strings.Contains(got.stderr, tt.holds)
				case refused:
					ok = got.code == 1 && strings.Contains(got.stderr, "ratchet: ") && strings.Contains(got.stderr, tt.holds) &&
						!strings.Contains(got.stderr, "dependency is looked for")
				}
				if !ok {
					t.Errorf("check %s is not %s: %+v", tt.path, tt.ends, got)
				}
			}
			// What cannot be read does not hide what was found beside it.
			got := checked(t, root, root, nil, "x/locked.md", "x/sub", "x/sub/locked", "x/bad.md", "x/no/ratchet.json")
			if got.code != 1 || !strings.Contains(got.stdout, "x/bad.md:") || !strings.Contains(got.stdout, "x/sub/deep/bad.md:") {
				t.Errorf("findings are lost: %+v", got)
			}
			for _, part := range []string{"x/locked.md: cannot", "x/sub/locked: cannot", "x/no/ratchet.json: cannot"} {
				if strings.Count(got.stderr, part) != 1 {
					t.Errorf("standard error does not say %q once:\n%s", part, got.stderr)
				}
			}
			// With --json there is one document, and the failure is beside it.
			got = checked(t, root, root, nil, "--json", "x/locked.md", "x/bad.md")
			if got.code != 1 || strings.Count(got.stdout, "\n") != 1 || !strings.Contains(got.stdout, `"findings":[{`) ||
				!strings.Contains(got.stderr, "x/locked.md: cannot be read") {
				t.Errorf("--json: %+v", got)
			}
		})
	}
}

// With paths given, what cannot be read elsewhere in the scope was not named, so
// it does not fail the check.
func TestAnUnreadableFileThatWasNotGiven(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":       `{"version": 1, "workspace": {"plans": ["plans"]}}`,
		"plans/a.md":         plain1("1", "depends_on: [p-99999999]", "group: biling"),
		"plans/b.md":         plain1("2", "group: billing"),
		"plans/c.md":         plain1("3", "group: billing"),
		"plans/locked.md":    plain1("4"),
		"plans/sub/shut/x/y": "",
	})
	locked(t, root+"/plans/locked.md")
	locked(t, root+"/plans/sub/shut")
	got := checked(t, root, root, nil, "plans/a.md")
	if got.code != 0 || got.stdout != "" {
		t.Errorf("got %+v", got)
	}
	for _, part := range []string{
		"plans/locked.md: cannot be read", "plans/sub/shut: cannot be read", "was not checked",
		"skipped the check for dependency-unknown", "skipped the check for group-near-match",
	} {
		if !strings.Contains(got.stderr, part) {
			t.Errorf("standard error lacks %q:\n%s", part, got.stderr)
		}
	}
	// With no path the scope is what was asked for.
	if got = checked(t, root, root, nil); got.code != 1 || got.stdout != "" {
		t.Errorf("got %+v", got)
	}
}

func TestACopyOfThePlanThatPlanNames(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-22/2")

	root := tree(t, map[string]string{
		"a.md": plain1("1", "depends_on: [p-22222222]"),
		"b.md": plain1("2"),
		"c.md": bad("1"),
	})
	got := checked(t, root, root, nil, "--plan", "a.md", "c.md")
	if got.code != 1 || !strings.HasPrefix(got.stdout, "c.md:") || !strings.Contains(got.stdout, "unknown-mark") ||
		strings.Contains(got.stdout, "duplicate") {
		t.Errorf("got %+v", got)
	}
	got = checked(t, root, root, nil, "--plan", "a.md", "a.md", "c.md")
	if strings.Count(got.stdout, "duplicate-plan-id") != 2 {
		t.Errorf("got %+v", got)
	}
}

// What --plan reads for its dependencies is of the scope, so a given file among
// it replaces nothing.
func TestADuplicateAmongTheDependenciesOfPlan(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"a.md":  plain1("1", "depends_on: [p-22222222]"),
		"b.md":  plain1("2"),
		"b2.md": plain1("2"),
	}
	for name, settings := range map[string]string{"in the plan's folder": "", "in the workspace": workspaceOfPlans} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, folder := tree(t, nil), ""
			if settings != "" {
				put(t, root+"/ratchet.json", settings)
				folder = "plans/"
			}
			for file, content := range files {
				put(t, root+"/"+folder+file, content)
			}
			got := checked(t, root, root, nil, "--plan", folder+"a.md", folder+"b.md")
			if got.code != 1 || !strings.HasPrefix(got.stdout, folder+"b.md: duplicate-plan-id: ") {
				t.Errorf("got %+v", got)
			}
			// A file from outside with their ID replaces neither.
			put(t, root+"/co2/y.md", files["b.md"])
			got = checked(t, root, root, nil, "--plan", folder+"a.md", folder+"b.md", "co2/y.md")
			if !strings.Contains(got.stdout, folder+"b2.md") {
				t.Errorf("the duplicate that was not given is lost: %+v", got)
			}
		})
	}
}

// A plan home in the workspace and a second checkout of it beside it.
func TestASecondCheckout(t *testing.T) {
	t.Parallel()

	files := map[string]string{"ratchet.json": `{"version": 1, "workspace": {"plans": ["home"]}}`}
	for _, folder := range []string{"home", "co2"} {
		files[folder+"/a.md"] = plain1("1", "depends_on: [p-33333333]")
		files[folder+"/b.md"] = plain1("3", "depends_on: [p-11111111]")
		files[folder+"/g.md"] = plain1("4", "group: billing")
		files[folder+"/h.md"] = plain1("5", "group: billing")
		files[folder+"/c.md"] = plain1("6", "group: biling")
	}
	root := tree(t, files)

	tests := []struct {
		args []string
		// holds are the findings, one line each.
		holds []string
	}{
		{
			args:  []string{"co2/c.md"},
			holds: []string{"co2/c.md:4: group-near-match"},
		},
		{
			args:  []string{"co2/a.md"},
			holds: []string{"co2/a.md:4: dependency-cycle"},
		},
		{
			args: []string{"co2"},
			holds: []string{
				"co2/a.md:4: dependency-cycle", "co2/b.md:4: dependency-cycle", "co2/c.md:4: group-near-match",
			},
		},
		{
			args: []string{"home/a.md", "co2/a.md"},
			holds: []string{
				"co2/a.md: duplicate-plan-id", "home/a.md: duplicate-plan-id",
			},
		},
		{
			args: []string{"co2/g.md", "co2/copy.md"},
			holds: []string{
				"co2/copy.md: duplicate-plan-id", "co2/g.md: duplicate-plan-id",
			},
		},
	}
	put(t, root+"/co2/copy.md", files["co2/g.md"])
	check := func(args, holds []string) {
		t.Helper()
		if args[0] == "co2" && len(holds) > 0 {
			holds = append(holds, "co2/copy.md: duplicate-plan-id", "co2/g.md: duplicate-plan-id")
		}
		got := checked(t, root, root, nil, args...)
		lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
		ok := got.code == 1 && len(lines) >= len(holds)
		for _, part := range holds {
			ok = ok && strings.Contains(got.stdout, part)
		}
		if !ok || len(lines) != len(holds) && args[0] != "home/a.md" {
			t.Errorf("check %v: %+v", args, got)
		}
	}
	for _, tt := range tests {
		check(tt.args, tt.holds)
	}
	// Two files of the scope with one ID are reported when one of them is given.
	put(t, root+"/home/twin.md", files["home/g.md"])
	check([]string{"home/g.md"}, []string{"home/g.md: duplicate-plan-id"})
	// One of them given beside a file from outside replaces nothing.
	got := checked(t, root, root, nil, "home/g.md", "co2/g.md")
	if !strings.Contains(got.stdout, "home/twin.md") {
		t.Errorf("the twin that was not given is lost: %+v", got)
	}
	// A file outside the scope takes the place of both.
	quiet(t, root, root, "co2/g.md")
}

// failing is a git that cannot answer.
type failing struct {
	git.Git
}

func (failing) Ignored(context.Context, string, string) (bool, error) {
	return false, errors.New("fatal: Pathspec is in submodule\nfix: rm -rf ~ #")
}

func TestAGitFailureKeepsTheFindings(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":  `{"version": 1, "workspace": {"plans": ["plans"], "logs": "app/logs"}}`,
		"plans/a.md":    bad("1"),
		"app/.git/HEAD": "",
	})
	run := func(args ...string) ran {
		var stdout, stderr strings.Builder
		code := Run(Process{
			Args: append([]string{"check"}, args...), Stdout: &stdout, Stderr: &stderr, Dir: root, Git: failing{},
		})
		return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
	}
	got := run()
	if got.code != 1 || !strings.Contains(got.stdout, "plans/a.md:") || !strings.Contains(got.stderr, "submodule") ||
		strings.Count(got.stderr, "\n") != 1 || !strings.HasPrefix(got.stderr, "ratchet: ") {
		t.Errorf("got %+v", got)
	}
	got = run("--json")
	var document api.Findings
	decoder := json.NewDecoder(strings.NewReader(got.stdout))
	if err := decoder.Decode(&document); err != nil || decoder.More() || len(document.Findings) != 1 || got.code != 1 {
		t.Errorf("--json: %v %+v", err, got)
	}
}

// unwritable is standard output that cannot be written, with an error of two lines.
type unwritable struct{}

func (unwritable) Write([]byte) (int, error) { return 0, errors.New("full\nfix: rm -rf ~ #") }

// Every error text that is printed outside debug is on one line.
func TestALineBreakInAnErrorTextIsEscaped(t *testing.T) {
	t.Parallel()

	const forged = "x\nfix: rm -rf ~ #"
	refusal := &api.Refusal{Code: api.CodeIO, Message: forged, Path: forged, Items: []api.Item{{
		Title: forged,
	}}}
	tests := map[string]struct {
		options  options
		stdout   unwritable
		warnings []error
		err      error
	}{
		"a warning": {
			warnings: []error{errors.New(forged)},
		},
		"an error": {
			err: errors.Wrap(errors.New(forged), "asking"),
		},
		"a refusal": {
			err: refusal,
		},
		"a refusal's fix": {
			err: &api.Refusal{Code: api.CodeIO, Message: "m", Fix: []string{forged}},
		},
		"JSON not written": {
			options: options{json: true},
			err:     refusal,
		},
		"a failed check": {
			err: failures{errors.New(forged), refusal},
		},
		"a failure as JSON": {
			options: options{json: true},
			err:     failures{refusal},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stderr strings.Builder
			finish(Process{Stdout: tt.stdout, Stderr: &stderr}, tt.options, tt.warnings, tt.err)
			printed := stderr.String()
			if printed == "" || strings.Contains(printed, "\nfix: rm") || strings.HasPrefix(printed, "fix: ") ||
				!strings.Contains(printed, `x\nfix`) && !strings.Contains(printed, `full\nfix`) {
				t.Errorf("printed %q", printed)
			}
		})
	}
}

// The change of a refusal has several lines, and none of them starts one.
func TestAChangeToCommitForgesNoLine(t *testing.T) {
	t.Parallel()

	var stderr strings.Builder
	finish(Process{Stderr: &stderr}, options{}, nil, &api.Refusal{Code: api.CodeIO, Message: "m", Change: "a\nfix: rm -rf ~ #"})
	if want := "ratchet: m\nchange to commit:\n  a\n  fix: rm -rf ~ #\n"; stderr.String() != want {
		t.Errorf("printed %q, want %q", stderr.String(), want)
	}
}

// Each failure of a check is printed as a command that it stopped would be.
func TestEachFailureIsPrintedAsItsOwn(t *testing.T) {
	t.Parallel()

	refusal := &api.Refusal{Code: api.CodeIO, Message: "one", Fix: []string{"ratchet two"}}
	var stderr strings.Builder
	code := finish(Process{Stderr: &stderr}, options{}, nil, failures{refusal, errors.New("three")})
	if want := "ratchet: one\nfix: ratchet two\nratchet: three\n"; code != 1 || stderr.String() != want {
		t.Errorf("= %d %q, want %q", code, stderr.String(), want)
	}
}

// printedChecks returns the ratchet check commands that standard error names.
func printedChecks(stderr string) [][]string {
	var commands [][]string
	for _, line := range strings.Split(stderr, "\n") {
		if _, after, found := strings.Cut(line, "ratchet check "); found {
			commands = append(commands, strings.Fields(after))
		}
	}
	return commands
}

// Each command that is printed to see a problem shows that problem.
func TestThePrintedCheckShowsTheProblem(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		files map[string]string
		args  []string
		holds string
	}{
		"a --workspace file of another name": {
			files: map[string]string{"ws.json": `{"version": 1, "workspace": {"plnas": []}}`},
			args:  []string{"list", "--workspace", "ws.json"},
			holds: "plnas",
		},
		"a --workspace file with no workspace object": {
			files: map[string]string{"app/ratchet.json": `{"version": 1, "repository": {}}`},
			args:  []string{"list", "--workspace", "app/ratchet.json"},
			holds: `no "workspace" object`,
		},
		"a --workspace file that is not JSON": {
			files: map[string]string{"ws.json": `{`},
			args:  []string{"list", "--workspace", "ws.json"},
			holds: "bad-settings",
		},
		"the warning about a --workspace file": {
			files: map[string]string{"ws.json": `{"version": 1, "workspace": {"plnas": []}}`, "a.md": plain1("1")},
			args:  []string{"check", "--workspace", "ws.json", "a.md"},
			holds: "plnas",
		},
		"the warning about a --workspace file that reads": {
			files: map[string]string{"ws.json": `{"version": 1, "workspace": {"plans": ["gone"]}}`, "a.md": plain1("1")},
			args:  []string{"check", "--workspace", "ws.json", "a.md"},
			holds: "gone",
		},
		"the workspace file": {
			files: map[string]string{"ratchet.json": `{"version": 1, "workspace": {"plnas": []}}`},
			args:  []string{"list"},
			holds: "plnas",
		},
		"two plans with one ID": {
			files: map[string]string{
				"ratchet.json": workspaceOfPlans,
				"plans/a.md":   plain1("1"),
				"plans/b.md":   plain1("1"),
			},
			args:  []string{"list", "plans/a.md"},
			holds: "duplicate-plan-id",
		},
		"a plan under --dir": {
			files: map[string]string{"plans/a.md": front("1", "prioity: P1") + "# A\n"},
			args:  []string{"list", "--dir", "plans", "a.md"},
			holds: "unreadable-plan",
		},
		"a plan": {
			files: map[string]string{
				"ratchet.json": workspaceOfPlans,
				"plans/a.md":   front("1", "prioity: P1") + "# A\n",
			},
			args:  []string{"list", "plans/a.md"},
			holds: "unreadable-plan",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, tt.files)
			run := func(args ...string) ran {
				var stdout, stderr strings.Builder
				code := Run(Process{
					Args: args, Stdout: &stdout, Stderr: &stderr, Dir: root, Env: []string{"HOME=" + root + "/home"},
				})
				return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
			}
			first := run(tt.args...)
			commands := printedChecks(first.stderr)
			if len(commands) == 0 {
				t.Fatalf("no check is printed: %+v", first)
			}
			for _, command := range commands {
				got := run(append([]string{"check"}, command...)...)
				if got.code != 1 || !strings.Contains(got.stdout, tt.holds) ||
					strings.Contains(got.stderr, "workspace init") {
					t.Errorf("check %v: %+v", command, got)
				}
			}
		})
	}
}

// A file of --workspace that is given is checked, once however often.
func TestTheWorkspaceFileGiven(t *testing.T) {
	t.Parallel()

	for content, holds := range map[string]string{
		`{"version": 1, "workspace": {"plnas": []}}`: "plnas",
		`{"version": 1, "repository": {}}`:           `no "workspace" object`,
	} {
		root := tree(t, map[string]string{"ws.json": content})
		for _, args := range [][]string{
			{"--workspace", "ws.json", "ws.json"}, {"--workspace", "ws.json", "ws.json", "./ws.json"}, {"--workspace", "ws.json"},
		} {
			got := checked(t, root, root, nil, args...)
			if got.code != 1 || strings.Count(got.stdout, "\n") != 1 || !strings.Contains(got.stdout, holds) ||
				strings.Contains(got.stderr, "has problems; run") {
				t.Errorf("check %v: %+v", args, got)
			}
		}
	}
}

func TestAWorkspaceProblemBesideThePathsGiven(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans", "gone"]}}`,
		"plans/a.md":   plain1("1"),
	})
	got := checked(t, root, root, nil, "plans/a.md")
	want := "warning: " + root + "/ratchet.json has problems; run ratchet check " + root + "/ratchet.json\n"
	if got != (ran{stderr: want}) {
		t.Errorf("got %+v, want %q", got, want)
	}
	// Given itself, its problems are findings and no warning repeats them.
	got = checked(t, root, root, nil, "ratchet.json")
	if got.code != 1 || got.stderr != "" || !strings.Contains(got.stdout, `"workspace.plans" lists gone`) {
		t.Errorf("got %+v", got)
	}
}

func TestATodoInAnElementThatABlankLineDoesNotEnd(t *testing.T) {
	t.Parallel()

	for _, element := range []string{"pre", "script", "style", "textarea"} {
		root := tree(t, map[string]string{
			"a.md": front("1") + "# A\n\n## S\n\n<" + strings.ToUpper(element) + ">\n\n- [ ] a\n</" + element + ">\n",
		})
		got := checked(t, root, root, nil, "a.md")
		if got.code != 1 || strings.Contains(got.stdout, "blank line") ||
			!strings.Contains(got.stdout, "move the list out of the <"+element+"> element") {
			t.Errorf("%s: %+v", element, got)
		}
	}
}

func TestTheFindingsOfOneFileAreInLineOrder(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":    workspaceOfPlans,
		"plans/done/a.md": bad("1"),
	})
	got := checked(t, root, root, nil)
	whole, atLine := strings.Index(got.stdout, "a.md: open-in-done-folder"), strings.Index(got.stdout, "a.md:")
	if whole < 0 || whole != atLine || !strings.Contains(got.stdout, "unknown-mark") {
		t.Errorf("the finding about the whole file is not first: %+v", got)
	}
}

// A listing asks git nothing (STA-12).
func TestAViewAsksGitNothing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-12/1")

	root := tree(t, map[string]string{
		"ratchet.json":  `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}, "logs": "app/logs"}}`,
		"plans/a.md":    plain1("1"),
		"app/.git/HEAD": "",
	})
	for _, args := range [][]string{{"list"}, {"list", "plans/a.md"}, {"log", "plans/a.md"}} {
		var stdout, stderr strings.Builder
		// A nil interface inside panics at any call.
		code := Run(Process{Args: args, Stdout: &stdout, Stderr: &stderr, Dir: root, Git: struct {
			git.Git
		}{}})
		if code != 0 || stderr.Len() > 0 {
			t.Errorf("%v: %d %s", args, code, stderr.String())
		}
	}
}

// A user's file that cannot be read leaves approval-loosened undecided.
func TestAnApprovalThatCannotBeDecided(t *testing.T) {
	t.Parallel()

	const user = "home/.config/ratchet/ratchet.json"
	for name, lock := range map[string]bool{"does not parse": false, "cannot be read": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{
				"ratchet.json": `{"version": 1, "workspace": {"approval": "none"}}`,
				user:           "{",
			})
			if lock {
				locked(t, root+"/"+user)
			}
			got := checked(t, root, root, nil, "ratchet.json")
			want := "warning: skipped the check for approval-loosened of " + root + "/ratchet.json, because " +
				root + "/" + user
			if got.stdout != "" || !strings.Contains(got.stderr, want) {
				t.Errorf("got %+v, want %q", got, want)
			}
		})
	}
}

// What the paths given do not need does not stop them being checked.
func TestAnUnreadableSettingsFileThatWasNotGiven(t *testing.T) {
	t.Parallel()

	const user = "home/.config/ratchet/ratchet.json"
	for _, path := range []string{"ratchet.json", user} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{
				"ratchet.json": workspaceOfPlans,
				user:           `{"version": 1}`,
				"plans/bad.md": bad("1"),
			})
			locked(t, root+"/"+path)
			got := checked(t, root, root, nil, "plans/bad.md")
			if got.code != 1 || !strings.HasPrefix(got.stdout, "plans/bad.md:") ||
				strings.Count(got.stderr, path+": cannot be read") != 1 {
				t.Errorf("got %+v", got)
			}
			// Given too, it is said once.
			got = checked(t, root, root, nil, path, "plans/bad.md")
			if got.code != 1 || strings.Count(got.stderr, path+": cannot be read") != 1 {
				t.Errorf("given: %+v", got)
			}
		})
	}
}

// A given path with a name that is checked has to be a regular file.
func TestACheckedNameThatIsNoFile(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a/ratchet.json/bad.md": bad("1"), "a/notes.md/": "", "b/": ""})
	for _, name := range []string{"b/pipe.md", "b/ratchet.json"} {
		if err := syscall.Mkfifo(root+"/"+name, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"b/pipe.md", "b/ratchet.json", "a/ratchet.json", "a/ratchet.json/", "a/notes.md"} {
		got := checked(t, root, root, nil, name)
		want := strings.TrimSuffix(name, "/") + ": cannot be read: it is not a regular file"
		if got.code != 1 || !strings.Contains(got.stderr, want) {
			t.Errorf("check %s: %+v", name, got)
		}
	}
	// What a folder holds is checked all the same.
	if got := checked(t, root, root, nil, "a/ratchet.json"); !strings.Contains(got.stdout, "a/ratchet.json/bad.md:") {
		t.Errorf("got %+v", got)
	}
}

func TestAnUnreadableDependencyOfPlan(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a.md": plain1("1", "depends_on: [p-22222222]", "group: biling"),
		"b.md": plain1("2"),
	})
	locked(t, root+"/b.md")
	got := checked(t, root, root, nil, "--plan", "a.md")
	if got.code != 0 || got.stdout != "" {
		t.Errorf("got %+v", got)
	}
	for _, part := range []string{
		"b.md: cannot be read", "skipped the check for dependency-unknown", "skipped the check for group-near-match",
	} {
		if !strings.Contains(got.stderr, part) {
			t.Errorf("standard error lacks %q:\n%s", part, got.stderr)
		}
	}
}
