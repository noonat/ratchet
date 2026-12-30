package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// gated is a plan with a step for each thing the detail view shows: a closed
// one that reused a pass, one waiting for an ack, a blocked one with a skipped
// todo, and an after-landing one.
func gated(t *testing.T) string {
	t.Helper()
	body := front("1", "priority: P1", "group: billing", "repos: [app]", "gates: [make check]") +
		"# Export\n\n" +
		"## Query\n\n- [x] Write the query\n\n" +
		"## Stream\n\n```ratchet\nacks: [{name: reviewed, claim: The rows stream}]\ngates: [make lint]\n```\n\n- [x] Stream the rows\n\n" +
		"## Ship\n\n- [-] Tag it\n- [ ] Announce it\n\n" +
		"## Restart\n\n```ratchet\nafter_landing: true\n```\n\n- [ ] Restart it\n\n"
	trees := func(v string) map[string]*string { return map[string]*string{"app": &v} }
	exit := func(n int) *int { return &n }
	gate := func(step, run string, code int) plan.Row {
		return plan.Row{
			Event: plan.EventGate, Step: step, Run: run, Repo: "app", Dir: ".", Exit: exit(code),
			Millis: 1500, Before: trees("t1"), After: trees("t1"),
		}
	}
	relied := func(step, run string, n int, reused bool) plan.Relied {
		return plan.Relied{Run: run, Repo: "app", Dir: ".", Step: stepID(t, body, step), At: at(n), Reused: reused}
	}
	return recorded(t, body,
		gate("Query", "make check", 0), // row 0
		plan.Row{
			Event: plan.EventClose, Step: "Query", Trees: trees("t1"), Acks: []string{},
			Relied: []plan.Relied{relied("Query", "make check", 0, false)},
		},
		gate("Stream", "make lint", 0), // row 2
		plan.Row{
			Event: plan.EventChecked, Step: "Stream", Trees: trees("t1"),
			Relied: []plan.Relied{relied("Query", "make check", 0, true), relied("Stream", "make lint", 2, false)},
		},
		plan.Row{Event: plan.EventBlock, By: plan.RoleAgent, Step: "Ship", Reason: "no tag key"},
		plan.Row{
			Event: plan.EventSkip, By: plan.RoleUser, Step: "Ship", Todo: todoID(t, body, "Tag it"),
			Text: "Tag it", Reason: "tags are automatic",
		},
		plan.Row{
			Event: plan.EventGate, Step: "s-abcdef", Title: "Old step", Run: "make", Repo: "app", Dir: ".",
			Exit: exit(1), Before: trees("t1"), After: trees("t1"),
		},
	)
}

func TestTheDetailView(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-11/1")
	testutil.Covers(t, "ORD-6/3")

	content := gated(t)
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "../app"}}}`,
		"w/plans/a.md":   content,
		"app/.git/HEAD":  "",
	})
	var document api.Detail
	decode(t, holds(t, root+"/w", nil, "list", "a", "--json"), &document)
	var after []bool
	for _, step := range document.Steps {
		after = append(after, step.AfterLanding)
	}
	if !slices.Equal(after, []bool{false, false, false, true}) {
		t.Errorf("after_landing by step: %v", after)
	}
	id := func(title string) string { return stepID(t, content, title) }
	todo := func(text string) string { return todoID(t, content, text) }
	prints(t, root+"/w",
		"Export\n"+
			"p-11111111  a.md\n"+
			"working  never approved, 1 blocked, 1 detached\n"+
			"approval: draft\n"+
			"work: started\n"+
			"ready to land: no\n"+
			"priority: P1\n"+
			"group: billing\n"+
			"steps closed: 1/4\n"+
			"\n"+id("Query")+"  Query  closed  1 of 1 done\n"+
			"  todos\n"+
			"    [x] "+todo("Write the query")+"  Write the query\n"+
			"  gates\n"+
			"    make check  (app, .)  passed at 2026-03-01T10:00:00Z in 1.5s\n"+
			"\n"+id("Stream")+"  Stream  waiting-for-acks  1 of 1 done\n"+
			"  todos\n"+
			"    [x] "+todo("Stream the rows")+"  Stream the rows\n"+
			"  gates\n"+
			"    make check  (app, .)  reused the pass of 2026-03-01T10:00:00Z\n"+
			"    make lint  (app, .)  passed at 2026-03-01T10:02:00Z in 1.5s\n"+
			"  acks\n"+
			"    reviewed  missing: The rows stream\n"+
			"  needs the acks: reviewed\n"+
			"\n"+id("Ship")+"  Ship  working, blocked: no tag key  0 of 2 done, 1 skipped\n"+
			"  todos\n"+
			"    [-] "+todo("Tag it")+"  Tag it  (skipped: tags are automatic)\n"+
			"    [ ] "+todo("Announce it")+"  Announce it\n"+
			"  gates\n"+
			"    make check  (app, .)  not run yet\n"+
			"\n"+id("Restart")+"  Restart  open, after landing  0 of 1 done\n"+
			"  todos\n"+
			"    [ ] "+todo("Restart it")+"  Restart it\n"+
			"  gates\n"+
			"    make check  (app, .)  not run yet\n"+
			"\ndetached steps\n"+
			"  s-abcdef  Old step  1 row\n",
		"list", "a")
}

func TestAStepThatHasNeverRunAGate(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-11/3")

	content := front("1", "repos: [app]", "gates: [make check]") + "# A\n\n" +
		"## Step\n\n```ratchet\ngates: [{run: make lint, dir: sub}]\n```\n\n- [x] Do it\n\n"
	root := tree(t, map[string]string{"a.md": content})
	// With no workspace file the repository has no directory, so the gate is
	// unknown to a close, and the view says so. The commands the plan declares
	// are still shown.
	got := holds(t, root, []string{
		"    make check  (app, .)  not run yet\n",
		"    make lint  (app, sub)  not run yet\n",
		`  gate unknown: the repository "app" is not mapped`,
		"  needs: a gate that is known, then ratchet done " + stepID(t, content, "Step") + " --dir .\n",
	}, "list", "a", "--dir", ".")
	if strings.Count(got, "not run yet") != 2 {
		t.Errorf("got:\n%s", got)
	}
}

func TestPlansThatWaitOnAPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-11/1")
	testutil.Covers(t, "STA-11/2")

	waits := "depends_on: [p-11111111]"
	root := tree(t, map[string]string{
		"a.md": front("1") + "# A\n\n" + steps(" "),
		"b.md": front("2", waits) + "# B\n\n" + steps(" "),
		"c.md": recorded(t, front("3", waits)+"# C\n\n"+steps("x"), closed("Step 1")),
		"d.md": front("4", waits) + "# D\n\n" + steps(" "),
		"e.md": front("5") + "# E\n\n" + steps(" "),
	})
	// The workspace's folder is the scope, so every plan in it is looked at.
	put(t, root+"/ratchet.json", `{"version": 1, "workspace": {"plans": ["."]}}`)
	holds(t, root, []string{"\nwaited on by\n  B  p-22222222\n  D  p-44444444\n\n"}, "list", "a")
	holds(t, root, []string{"\ndependencies\n  A  p-11111111  waiting, 0/1 steps closed\n"}, "list", "b")
}

func TestTheMarkersOfAStep(t *testing.T) {
	testutil.Covers(t, "STA-4/2")
	t.Parallel()

	body := front("1") + "# A\n\n" +
		"## Closed early\n\n- [x] One\n- [ ] Added later\n\n" +
		"## Forged\n\n- [x] Two\n\n" +
		"## Ahead\n\n- [/] Three\n\n" +
		"## Again\n\n- [ ] Four\n\n"
	content := recorded(t, body,
		closed("Closed early"),
		plan.Row{Event: plan.EventClose, Step: "Forged", Relied: []plan.Relied{}, Trees: map[string]*string{}, Acks: []string{"reviewed"}},
		plan.Row{
			Event: plan.EventOutOfOrder, By: plan.RoleUser, Via: "boss", Step: "Ahead", Todo: todoID(t, body, "Three"),
			Steps: []string{stepID(t, body, "Forged")}, Plans: []string{},
		},
		closed("Again"),
		plan.Row{Event: plan.EventReopen, By: plan.RoleUser, Step: "Again", Reason: "it broke"},
	)
	root := tree(t, map[string]string{"a.md": content})
	holds(t, root, []string{
		"Closed early  closed, with open todos  1 of 2 done\n",
		`Forged  working, close not backed: no ack row for "reviewed" that counts is above it  1 of 1 done` + "\n",
		"Ahead  working, started ahead of " + stepID(t, body, "Forged") + " by user via boss at 2026-03-01T10:02:00Z  0 of 1 done\n",
		"Again  working, reopened: it broke  0 of 1 done\n",
	}, "list", "a", "--dir", ".")
}

// The words that no test of status pins, printed by the first view to show them.
func TestTheWordsOfAStatus(t *testing.T) {
	t.Parallel()

	shelf := recorded(t, front("2")+"# Shelf\n\n"+steps(" "),
		plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "until May"})
	root := tree(t, map[string]string{
		"a.md": recorded(t, front("1", "depends_on: [p-22222222]")+"# A\n\n"+steps("/")),
		"b.md": shelf,
	})
	put(t, root+"/ratchet.json", `{"version": 1, "workspace": {"plans": ["."]}}`)
	holds(t, root, []string{"approval: draft\n", "work: started\n", "  Shelf  p-22222222  parked: until May\n"}, "list", "a")
	holds(t, root, []string{`"approval":"draft"`, `"work":"started"`, `"parked_reason":"until May"`}, "list", "a", "--json")
	holds(t, root, []string{"work: parked\n", "parked: until May\n"}, "list", "b")
}

func TestAPlanWithNoTitle(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-3/1")

	root := tree(t, map[string]string{"late.md": front("1") + steps(" ") + "# Too late\n"})
	prints(t, root,
		"1 open\n\nin progress: none\n\n"+
			"  --  late.md  late.md  draft  0/1\n"+
			"      warning: the plan has no title: give it a # heading above its first step\n",
		"list", "--dir", ".")
}

// A Decisions section is no step, and its checkbox is in no count.
func TestACheckboxInDecisionsIsInNoCount(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a.md": front("1") + "# A\n\n" + steps("x") + "## Decisions\n\n- [ ] Not a todo\n"})
	got := holds(t, root, []string{"steps closed: 0/1\n", "1 of 1 done"}, "list", "a", "--dir", ".")
	if strings.Contains(got, "Not a todo  ") || strings.Count(got, "  todos\n") != 1 {
		t.Errorf("got:\n%s", got)
	}
}

// The command line has no run to ask about yet, so the view is rendered from an
// engine that has one.
func TestTheDetailOfAPlanThatARunHolds(t *testing.T) {
	t.Parallel()

	content := front("1") + "# A\n\n## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] Do\n\n"
	content = recorded(t, content, plan.Row{
		Event: plan.EventChecked, Step: "Step", Relied: []plan.Relied{}, Trees: map[string]*string{},
	})
	root := tree(t, map[string]string{"a.md": content})
	pid := 7
	held := engine.Engine{Run: func(string) (*api.Run, error) {
		return &api.Run{PID: &pid, Started: "2026-03-01T10:00:00Z"}, nil
	}}
	detail, err := held.Detail(scope.Request{Dir: root, Folder: "."}, "a")
	if err != nil {
		t.Fatal(err)
	}
	got := detailPage(detail).render(false, false)
	for _, part := range []string{
		"working  never approved, run in progress\n",
		"a run holds the plan, process 7, started 2026-03-01T10:00:00Z\n",
		"  needs: the run closes the step when the attempt ends\n",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("the view does not hold %q:\n%s", part, got)
		}
	}
	if strings.Contains(got, "reviewed") {
		t.Errorf("the view names an ack:\n%s", got)
	}
}

func TestWhenAnEditedPlanWasMarkedReady(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n" + steps(" ")
	content := strings.Replace(recorded(t, body, ready(t, body)), "# A\n", "# A\n\nMore.\n", 1)
	root := tree(t, map[string]string{"a.md": content})
	holds(t, root, []string{"approval: edited since ready\n", "marked ready at: 2026-03-01T10:00:00Z\n"},
		"list", "a", "--dir", ".")
}
