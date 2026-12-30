package cli

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

func TestTheTextOfAReusedPass(t *testing.T) {
	t.Parallel()

	exit := 0
	var p page
	addGateRuns(&p, []api.GateRun{
		{
			Command: "make check",
			Repo:    "app",
			Dir:     ".",
			Outcome: api.OutcomeReused,
			At:      "2026-03-01T10:04:05Z",
		},
		{
			Command: "make web",
			Repo:    "web",
			Dir:     "ui",
			Outcome: api.OutcomePassed,
			At:      "2026-03-02T10:00:00Z",
			Exit:    &exit,
			Seconds: 2,
		},
	})
	const want = "  make check  (app, .)  reused the pass of 2026-03-01T10:04:05Z\n" +
		"  make web  (web, ui)  passed at 2026-03-02T10:00:00Z in 2s\n"
	if got := p.render(false, false); got != want {
		t.Errorf("text %q, want %q", got, want)
	}
}

// hooked is a workspace with one plan of one step. The gate's only command reads
// the script w/hook, which each test writes, in the repository app.
type hooked struct {
	root    string
	plan    string
	content string
	step    string
}

func newHooked(t *testing.T, hook string) hooked {
	t.Helper()
	body := front("1", "repos: [app]", `gates: [". ../hook"]`) + "# Export\n\n## Stream\n\n- [ ] Stream the rows\n"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"w/plans/a.md":   body,
		"w/app/f":        "",
		"w/hook":         hook,
	})
	return hooked{root: root + "/w", plan: root + "/w/plans/a.md", content: body, step: stepID(t, body, "Stream")}
}

// gateCommand runs ratchet with the environment a gate's commands need.
func gateCommand(dir string, args ...string) ran {
	return gateCommandWith(nil, dir, args...)
}

// gateCommandWith is gateCommand with the git that takes the fingerprints.
func gateCommandWith(with git.Git, dir string, args ...string) ran {
	var stdout, stderr strings.Builder
	code := Run(Process{
		Args: args, Stdout: &stdout, Stderr: &stderr, Dir: dir,
		Env: []string{"PATH=" + os.Getenv("PATH"), "RATCHET_GATE_SLOTS=0"}, Git: with,
	})
	return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func (g hooked) gate(t *testing.T) (ran, api.GateResult) {
	t.Helper()
	got := gateCommand(g.root, "gate", g.step, "--json")
	var document api.GateResult
	decode(t, got.stdout, &document)
	return got, document
}

func TestAGateIsRunAndClosesNothing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-6/1")

	g := newHooked(t, "echo to-out; echo to-err >&2")
	got, document := g.gate(t)

	if got.code != 0 || !document.Passed || document.Step != g.step || document.Workspace != g.root+"/ratchet.json" {
		t.Fatalf("%d %+v\n%s", got.code, document, got.stderr)
	}
	exit := 0
	want := api.GateRun{Command: ". ../hook", Repo: "app", Dir: ".", Outcome: api.OutcomePassed, Exit: &exit}
	if len(document.Gates) != 1 {
		t.Fatalf("%+v", document.Gates)
	}
	run := document.Gates[0]
	run.At, run.Seconds = "", 0
	if !reflect.DeepEqual(run, want) {
		t.Errorf("run %+v, want %+v", run, want)
	}
	for _, line := range []string{"1| to-out\n", "1| to-err\n"} {
		if !strings.Contains(got.stderr, line) {
			t.Errorf("standard error does not hold %q:\n%s", line, got.stderr)
		}
	}
	if after := content(t, g.plan); !strings.HasPrefix(after, g.content) {
		t.Errorf("the plan above its record changed:\n%s", after)
	}
	written := rows(t, g.plan, plan.EventGate)
	if len(written) != 1 || written[0].Step != g.step || written[0].By != plan.RoleRatchet {
		t.Errorf("rows %+v", written)
	}

	// Each run is another row, because ratchet gate reuses no pass, also one that
	// a close would reuse.
	fake := gitfake.New(t)
	fake.Init(g.root + "/app")
	fake.CommitAll(g.root + "/app")
	gateCommandWith(fake, g.root, "gate", g.step)
	text := gateCommandWith(fake, g.root, "gate", g.step)
	if text.code != 0 || !strings.HasPrefix(text.stdout, "  . ../hook  (app, .)  passed at ") {
		t.Errorf("%d %q\n%s", text.code, text.stdout, text.stderr)
	}
	if got := len(rows(t, g.plan, plan.EventGate)); got != 3 {
		t.Errorf("%d rows", got)
	}
}

func TestAFailedGateSaysWhatFailedAndHowToRunItAgain(t *testing.T) {
	t.Parallel()

	g := newHooked(t, "exit 3")
	got, document := g.gate(t)

	if got.code != 1 || document.Passed || len(document.Gates) != 1 || document.Gates[0].Outcome != api.OutcomeFailed {
		t.Fatalf("%d %+v\n%s", got.code, document, got.stderr)
	}
	if document.Error == nil || document.Error.Code != api.CodeGateFailed {
		t.Errorf("error %+v", document.Error)
	}
	for _, said := range []string{
		`the gate of the step "Stream" failed`, "\n  . ../hook (app, .)\n", "fix: ratchet gate " + g.step + "\n",
	} {
		if !strings.Contains(got.stderr, said) {
			t.Errorf("standard error does not hold %q:\n%s", said, got.stderr)
		}
	}
	if written := rows(t, g.plan, plan.EventGate); len(written) != 1 || written[0].Exit == nil || *written[0].Exit != 3 {
		t.Errorf("rows %+v", written)
	}
}

func TestAGateOfATodoIsRefused(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-6/3")

	g := newHooked(t, "exit 0")
	refusal := refusedWhole(t, g.root, "gate", todoID(t, g.content, "Stream the rows"))

	if refusal.Code != api.CodeGateOnTodo || !slices.Equal(refusal.Fix, []string{"ratchet gate " + g.step}) {
		t.Errorf("%+v", refusal)
	}
	if after := content(t, g.plan); after != g.content {
		t.Errorf("the plan changed:\n%s", after)
	}
}

// parked is the row of a park.
var parked = plan.Row{At: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}

func TestAGateThatCannotBeRunIsRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		plan string
		code api.Code
	}{
		{
			name: "a parked plan",
			plan: recorded(t, front("1", "repos: [app]", "gates: [exit 0]")+"## Stream\n\n- [ ] x\n", parked),
			code: api.CodeParked,
		},
		{
			name: "a step block that cannot be read",
			plan: front("1", "repos: [app]") + "## Stream\n\n```ratchet\ngates: {\n```\n\n- [ ] x\n",
			code: api.CodeUnreadableBlock,
		},
		{
			name: "a repository that is not mapped",
			plan: front("1", "repos: [lib]", "gates: [exit 0]") + "## Stream\n\n- [ ] x\n",
			code: api.CodeUnmappedRepo,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{
				"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
				"plans/a.md":   tt.plan,
				"app/f":        "",
			})
			refusal := refusedWhole(t, root, "gate", stepID(t, tt.plan, "Stream"))
			if refusal.Code != tt.code || content(t, root+"/plans/a.md") != tt.plan {
				t.Errorf("%+v", refusal)
			}
		})
	}
}

func TestAStepWithNoGateRunsNothing(t *testing.T) {
	t.Parallel()

	body := front("1") + "## Stream\n\n- [ ] x\n"
	root := tree(t, map[string]string{"a.md": body})
	id := stepID(t, body, "Stream")

	prints(t, root, "the step  Stream  has no gate command, so nothing was run\n", "gate", id, "--plan", "a.md")
	prints(t, root, `{"step":"`+id+`","passed":true,"gates":[]}`+"\n", "gate", id, "--plan", "a.md", "--json")
	if after := content(t, root+"/a.md"); after != body {
		t.Errorf("the plan changed:\n%s", after)
	}
}

// The command changes the plan while the gate runs, which holds no lock.
func TestAPlanThatChangedWhileItsGateRan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		hook string
		// next is what the file w/next.md holds, from the plan as it was.
		next func(body string) string
		// code is of the refusal that says the results are not recorded, and
		// empty when the rows are written.
		code api.Code
		// said is in the message.
		said string
		// failed is set where the gate's command failed too.
		failed bool
	}{
		{
			name: "a todo was marked",
			hook: "cp ../next.md ../plans/a.md",
			next: func(body string) string { return strings.Replace(body, "- [ ]", "- [x]", 1) },
		},
		{
			name: "the gate was edited",
			hook: "cp ../next.md ../plans/a.md",
			next: func(body string) string { return strings.Replace(body, `gates: [". ../hook"]`, "gates: [make]", 1) },
		},
		{
			name: "the plan was parked",
			hook: "cp ../next.md ../plans/a.md",
			next: func(body string) string { return recorded(t, body, parked) },
		},
		{
			name: "the step was retitled",
			hook: "cp ../next.md ../plans/a.md",
			next: func(body string) string { return strings.Replace(body, "## Stream", "## Ship", 1) },
			code: api.CodeIDChanged,
			said: "its title may have been edited",
		},
		{
			name: "another plan is at the path",
			hook: "cp ../next.md ../plans/a.md",
			next: func(body string) string { return strings.Replace(body, planID("1"), planID("2"), 1) },
			code: api.CodeIDChanged,
			said: "no longer holds the plan " + planID("1"),
		},
		{
			name: "the plan cannot be read",
			hook: "cp ../next.md ../plans/a.md",
			next: func(body string) string { return strings.Replace(body, "ratchet: 1", "ratchet: 9", 1) },
			code: api.CodeUnreadablePlan,
		},
		{
			name: "the plan was renamed",
			hook: "mv ../plans/a.md ../plans/b.md",
			code: api.CodeIO,
		},
		{
			name:   "the plan was removed by a command that failed",
			hook:   "rm ../plans/a.md; false",
			code:   api.CodeIO,
			failed: true,
		},
		{
			name: "the plan was removed",
			hook: "rm ../plans/a.md",
			code: api.CodeIO,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newHooked(t, tt.hook)
			if tt.next != nil {
				put(t, g.root+"/next.md", tt.next(g.content))
			}
			got, document := g.gate(t)

			// The result of the commands is printed whether it was recorded or not.
			if document.Passed == tt.failed || len(document.Gates) != 1 {
				t.Fatalf("%+v\n%s", document, got.stderr)
			}
			said := strings.Contains(got.stderr, "the gate's commands ran, and their results are not in the plan's record: ")
			if tt.code == "" {
				if document.Error != nil {
					t.Errorf("error %+v", document.Error)
				}
				if got.code != 0 || said || len(rows(t, g.plan, plan.EventGate)) != 1 {
					t.Errorf("%d\n%s\n%s", got.code, got.stderr, content(t, g.plan))
				}
				return
			}
			if tt.code == api.CodeIDChanged && !strings.Contains(got.stderr, "\nfix: ratchet list") {
				t.Errorf("no command to run:\n%s", got.stderr)
			}
			if got.code != 1 || !said || !strings.Contains(got.stderr, tt.said) {
				t.Errorf("%d\n%s", got.code, got.stderr)
			}
			// The document says why too, beside what the commands gave.
			if e := document.Error; e == nil || e.Code != tt.code || !strings.Contains(e.Message, "not in the plan's record") {
				t.Errorf("error %+v", e)
			}
			for _, name := range []string{"a.md", "b.md"} {
				if after, err := os.ReadFile(g.root + "/plans/" + name); err == nil && strings.Contains(string(after), `"event":"gate"`) {
					t.Errorf("%s has a row:\n%s", name, after)
				}
			}
		})
	}
}

// printed is a writer that calls then once the text has been written to it.
type printed struct {
	strings.Builder
	text string
	then func()
}

func (p *printed) Write(b []byte) (int, error) {
	n, err := p.Builder.Write(b)
	if strings.Contains(p.String(), p.text) {
		p.then()
	}
	return n, err
}

func TestACanceledCommandIsNotRecorded(t *testing.T) {
	t.Parallel()

	body := front("1", "repos: [app]", `gates: ["true", "echo up; sleep 100"]`) + "## Stream\n\n- [ ] x\n"
	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"plans/a.md":   body,
		"app/f":        "",
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stdout strings.Builder
	stderr := &printed{text: "2| up\n", then: cancel}
	code := Run(Process{
		Args: []string{"gate", stepID(t, body, "Stream"), "--json"}, Stdout: &stdout, Stderr: stderr, Dir: root,
		Env:       []string{"PATH=" + os.Getenv("PATH"), "RATCHET_GATE_SLOTS=0"},
		Interrupt: func() (context.Context, context.CancelFunc) { return ctx, cancel },
	})

	var document api.GateResult
	decode(t, stdout.String(), &document)
	if code != 1 || document.Passed || len(document.Gates) != 2 || document.Gates[1].Outcome != api.OutcomeCanceled {
		t.Errorf("%d %+v", code, document)
	}
	if !strings.Contains(stderr.String(), "ratchet: the gate was canceled") {
		t.Errorf("standard error:\n%s", stderr.String())
	}
	if written := rows(t, root+"/plans/a.md", plan.EventGate); len(written) != 1 || written[0].Run != "true" {
		t.Errorf("rows %+v", written)
	}
}

// A command runs in the folder that the workspace maps its repository to,
// however the plans were found and wherever it is run from.
func TestAGateRunsInTheSameFoldersUnderEveryScope(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-5/6")
	testutil.Covers(t, "DIS-6/1")

	body := front("1", "repos: [app]", "gates: [pwd, {run: pwd, dir: docs}]") + "## Stream\n\n- [ ] x\n"
	root := tree(t, map[string]string{
		"w/ratchet.json":   `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"w/plans/a.md":     body,
		"w/app/.git/HEAD":  "",
		"w/app/docs/index": "",
		"home/b.md":        body,
	})
	id := stepID(t, body, "Stream")
	for _, tt := range []struct {
		name  string
		dir   string
		flags []string
	}{
		{
			name: "the workspace's plans",
			dir:  root + "/w/app/docs",
		},
		{
			name:  "--plan",
			dir:   root + "/w/app",
			flags: []string{"--plan", root + "/w/plans/a.md"},
		},
		{
			name:  "--dir naming a plan home elsewhere",
			dir:   root + "/w",
			flags: []string{"--dir", root + "/home"},
		},
	} {
		got := gateCommand(tt.dir, append([]string{"gate", id}, tt.flags...)...)
		for _, line := range []string{"1| " + root + "/w/app\n", "2| " + root + "/w/app/docs\n"} {
			if got.code != 0 || !strings.Contains(got.stderr, line) {
				t.Errorf("%s: %d, standard error does not hold %q:\n%s", tt.name, got.code, line, got.stderr)
			}
		}
	}
}

// failsAfter is a git that takes the first fingerprint and no other.
type failsAfter struct {
	git.Git
	taken *int
}

func (g failsAfter) Fingerprint(ctx context.Context, root string, o git.FingerprintOptions) (string, error) {
	if *g.taken++; *g.taken > 1 {
		return "", errors.New("the index has unmerged paths")
	}
	return g.Git.Fingerprint(ctx, root, o)
}

// A repository that cannot be fingerprinted after the commands fails them, as
// changed files do, and the refusal gives the reason and not the advice for
// files that a gate writes.
func TestAGateWhoseSecondFingerprintFailsSaysWhy(t *testing.T) {
	t.Parallel()

	g := newHooked(t, "true")
	fake := gitfake.New(t)
	fake.Init(g.root + "/app")
	fake.CommitAll(g.root + "/app")
	got := gateCommandWith(failsAfter{Git: fake, taken: new(int)}, g.root, "gate", g.step)

	for _, said := range []string{
		"no fingerprint of the repository app could be taken both before and after the commands ran",
		"the index has unmerged paths",
	} {
		if !strings.Contains(got.stderr, said) {
			t.Errorf("standard error does not hold %q:\n%s", said, got.stderr)
		}
	}
	if got.code != 1 || strings.Contains(got.stderr, ".gitignore") || strings.Contains(got.stderr, "files changed") {
		t.Errorf("%d\n%s", got.code, got.stderr)
	}
}

// A step can make the folder that its own gate runs in, so a check does not
// report one that is not there.
func TestAGateFolderThatTheStepMakes(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-6/4")

	body := front("1", "repos: [app]", "gates: [{run: pwd, dir: build}]") + "# Export\n\n## Stream\n\n- [ ] x\n"
	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"plans/a.md":   body,
		"app/f":        "",
	})
	if got := gateCommand(root, "check"); got.code != 0 {
		t.Errorf("check %d\n%s%s", got.code, got.stdout, got.stderr)
	}
	id := stepID(t, body, "Stream")
	got := gateCommand(root, "gate", id)
	if want := root + `/app/build, which a command of repository "app" runs in, is not there`; got.code != 1 ||
		!strings.Contains(got.stderr, want) {
		t.Errorf("%d, standard error does not hold %q:\n%s", got.code, want, got.stderr)
	}
	put(t, root+"/app/build/", "")
	if got := gateCommand(root, "gate", id); got.code != 0 {
		t.Errorf("%d\n%s", got.code, got.stderr)
	}
}
