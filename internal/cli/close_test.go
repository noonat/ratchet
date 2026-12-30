package cli

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// started starts the step of the workspace, whose gate then runs on done.
func started(t *testing.T, hook string) hooked {
	t.Helper()
	g := newHooked(t, hook)
	if got := gateCommand(g.root, "start", g.step); got.code != 0 {
		t.Fatal(got.stderr)
	}
	return g
}

// done runs ratchet done on the step with --json, and returns its result.
func (g hooked) done(t *testing.T) (ran, api.Result) {
	t.Helper()
	got := gateCommand(g.root, "done", g.step, "--json")
	var document api.Results
	decode(t, got.stdout, &document)
	if len(document.Results) != 1 {
		t.Fatalf("%+v\n%s", document, got.stderr)
	}
	return got, document.Results[0]
}

func TestDoneOnAStepClosesIt(t *testing.T) {
	t.Parallel()

	g := started(t, "echo to-out")
	got := gateCommand(g.root, "done", g.step)
	if got.code != 0 || !strings.Contains(got.stderr, "1| to-out\n") {
		t.Fatalf("%d\n%s\n%s", got.code, got.stdout, got.stderr)
	}
	for _, want := range []string{"  . ../hook  (app, .)  passed at ", g.step + "  working -> closed", "note: finished t-"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("standard output does not hold %q:\n%s", want, got.stdout)
		}
	}
	if len(rows(t, g.plan, plan.EventClose)) != 1 {
		t.Errorf("%s", content(t, g.plan))
	}
	again := gateCommand(g.root, "done", g.step)
	if again.code != 0 || !strings.Contains(again.stdout, "already closed, nothing changed") {
		t.Errorf("%d %q\n%s", again.code, again.stdout, again.stderr)
	}
}

func TestDoneOnAStepWithAFailingGatePrintsItsRuns(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-13/3")

	g := started(t, "echo why; exit 3")
	got, result := g.done(t)

	if got.code != 1 || result.OK || result.After != nil || result.Error == nil || result.Error.Code != api.CodeGateFailed {
		t.Fatalf("%d %+v %+v", got.code, result, result.Error)
	}
	if c := result.Close; c == nil || c.Status != "working" || len(c.Gates) != 1 ||
		c.Gates[0].Outcome != api.OutcomeFailed || *c.Gates[0].Exit != 3 {
		t.Errorf("close %+v", result.Close)
	}
	for _, want := range []string{"1| why\n", "fix: ratchet done " + g.step} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("standard error does not hold %q:\n%s", want, got.stderr)
		}
	}
	text := gateCommand(g.root, "done", g.step)
	if text.code != 1 || !strings.Contains(text.stdout, "failed") || strings.Contains(text.stdout, "->") {
		t.Errorf("%d %q\n%s", text.code, text.stdout, text.stderr)
	}
}

func TestDoneOnAStepReusesAPassAndSaysSo(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-9/1")

	g := started(t, "true")
	fake := gitfake.New(t)
	fake.Init(g.root + "/app")
	fake.CommitAll(g.root + "/app")
	if got := gateCommandWith(fake, g.root, "gate", g.step); got.code != 0 {
		t.Fatal(got.stderr)
	}
	ran := rows(t, g.plan, plan.EventGate)[0].At.Format("2006-01-02T15:04:05Z")
	// The plan is put back, so that the close can be run twice.
	before := content(t, g.plan)
	got := gateCommandWith(fake, g.root, "done", g.step)
	if got.code != 0 || !strings.Contains(got.stdout, "  . ../hook  (app, .)  reused the pass of "+ran+"\n") {
		t.Errorf("%d %q\n%s", got.code, got.stdout, got.stderr)
	}
	put(t, g.plan, before)
	got = gateCommandWith(fake, g.root, "done", g.step, "--json")
	var document api.Results
	decode(t, got.stdout, &document)
	if c := document.Results[0].Close; c == nil || c.Gates[0].Outcome != api.OutcomeReused || c.Gates[0].At != ran {
		t.Errorf("%s", got.stdout)
	}
}

func TestAStepAmongOtherIDsIsRefused(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-2/4")

	body, id := twoSteps(t)
	dir := tree(t, map[string]string{"p/a.md": body})
	got := refusedWhole(t, dir, "done", id.one, id.a, "--dir", "p")
	if got.Code != api.CodeStepAlone || !strings.Contains(got.Message, "closed on its own") ||
		len(got.Fix) != 2 || got.Fix[0] != "ratchet done "+id.a+" --dir p" || got.Fix[1] != "ratchet done "+id.one+" --dir p" {
		t.Errorf("%+v", got)
	}
	if after := content(t, dir+"/p/a.md"); after != body {
		t.Errorf("the plan changed:\n%s", after)
	}
}

// A gate can be run on a closed step, and one can close while it runs.
func TestAStepClosedWhileItsGateRanKeepsTheRows(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		hook string
		code int
	}{
		{
			name: "a gate that passed",
			hook: "cp ../next.md ../plans/a.md",
		},
		{
			name: "a gate that failed",
			hook: "cp ../next.md ../plans/a.md; false",
			code: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newHooked(t, tt.hook)
			put(t, g.root+"/next.md", recorded(t, g.content, closed("Stream")))
			got, document := g.gate(t)
			if got.code != tt.code || document.Passed != (tt.code == 0) {
				t.Errorf("%d %+v\n%s", got.code, document, got.stderr)
			}
			if len(rows(t, g.plan, plan.EventGate)) != 1 || len(rows(t, g.plan, plan.EventClose)) != 1 {
				t.Errorf("%s", content(t, g.plan))
			}
		})
	}
}

func TestDoneOnAStepWhoseGateHasNoDirectory(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-6/2")

	body := front("1", "repos: [app, web]") + "# Export\n\n## Stream\n\n```ratchet\ngates:\n" +
		"  - {run: make, repo: web}\n```\n\n- [ ] Stream the rows\n"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"w/plans/a.md":   body,
		"w/app/f":        "",
	}) + "/w"
	step := stepID(t, body, "Stream")
	for _, args := range [][]string{{"list"}, {"start", step}} {
		if got := gateCommand(root, args...); got.code != 0 {
			t.Fatalf("%q: %s", args, got.stderr)
		}
	}
	before := content(t, root+"/plans/a.md")
	got := gateCommand(root, "done", step)
	if got.code != 1 || !strings.Contains(got.stderr, "web") || !strings.Contains(got.stderr, root+"/ratchet.json") {
		t.Errorf("%d\n%s", got.code, got.stderr)
	}
	if after := content(t, root+"/plans/a.md"); after != before {
		t.Errorf("the plan changed:\n%s", after)
	}
}

func TestDoneOnAStepWithNoWorkspace(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-6/5")

	body := front("1", "repos: [app]", "gates: [make]") + "# Export\n\n## Stream\n\n- [ ] Stream the rows\n"
	root := tree(t, map[string]string{"plans/a.md": body})
	step := stepID(t, body, "Stream")
	for _, args := range [][]string{{"list", "--dir", "plans"}, {"start", step, "--dir", "plans"}} {
		if got := gateCommand(root, args...); got.code != 0 {
			t.Fatalf("%q: %s", args, got.stderr)
		}
	}
	got := gateCommand(root, "done", step, "--dir", "plans")
	if got.code != 1 || !strings.Contains(got.stderr, "ratchet workspace init") {
		t.Errorf("%d\n%s", got.code, got.stderr)
	}
}
