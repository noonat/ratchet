package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// badRecord is a plan that cannot be read, whose front matter can.
func badRecord(t *testing.T, digit string, lines ...string) string {
	t.Helper()
	return front(digit, lines...) + "# Broken\n\n" + steps("/") + "## Record\n\n```ratchet-record\nnot a row\n```\n"
}

func TestAnUnreadablePlanStaysInItsGroup(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a.md": front("1", "priority: P1", "group: billing") + "# A\n\n" + steps(" "),
		"b.md": badRecord(t, "2", "priority: P2", "group: billing"),
		"c.md": front("3", "priority: P3", "group: billing") + "# C\n\n" + steps(" "),
	})
	got := holds(t, root, []string{"billing\n  P1  a.md", "  b.md  cannot be read", "  P3  c.md"}, "list", "--dir", ".")
	if strings.Count(got, "billing\n") != 1 || strings.Contains(got, "(no group)") {
		t.Errorf("the group is split:\n%s", got)
	}
}

func TestADependencyThatCountsDoNotExplain(t *testing.T) {
	t.Parallel()

	body := front("2") + "# Broken\n\n" + steps("x", " ") + "## Record\n\n```ratchet-record\nnot a row\n```\n"
	// All of its steps are closed, and a finding holds it back.
	odd := front("3") + "# Odd\n\n" + steps("x") + "- [?] Lost\n"
	odd = recorded(t, odd+"\n", closed("Step 1"))
	root := tree(t, map[string]string{
		"a.md":      front("1", "depends_on: [p-22222222, p-33333333, p-44444444, p-99999999]") + "# A\n\n" + steps(" "),
		"b.md":      body,
		"c.md":      odd,
		"twin-1.md": front("4") + "# Twin\n\n" + steps(" "),
		"twin-2.md": front("4") + "# Twin\n\n" + steps(" "),
	})
	flags := "waiting on Broken (the plan cannot be read), Odd (the plan has a finding: unknown-mark at line "
	holds(t, root, []string{
		flags,
		"p-44444444 (more than one file has this plan ID)",
		"p-99999999 (no plan has this ID)",
	}, "list", "--dir", ".")
	holds(t, root, []string{
		"  Broken  p-22222222  waiting: the plan cannot be read\n",
		"  Odd  p-33333333  waiting: the plan has a finding: unknown-mark at line ",
		"  p-44444444  more than one file has this plan ID\n",
		"  p-99999999  no plan has this ID\n",
	}, "list", "a", "--dir", ".")

	var detail api.Detail
	decode(t, holds(t, root, nil, "list", "a", "--dir", ".", "--json"), &detail)
	for _, d := range detail.Dependencies {
		if d.Reason == "" || d.Closed != nil || d.BeforeLanding != nil {
			t.Errorf("got %+v, want a reason and no counts", d)
		}
	}
}

// The paths are in the reverse of the order that groups and priorities give.
func TestTheOrderOfTheOverview(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-14/2")
	testutil.Covers(t, "ORD-15/1")
	testutil.Covers(t, "ORD-16/1")
	testutil.Covers(t, "STA-10/1")

	plan := func(digit, title string, lines ...string) string {
		return front(digit, lines...) + "# " + title + "\n\n" + steps(" ")
	}
	root := tree(t, map[string]string{
		"a.md": plan("1", "Alone"),
		"b.md": plan("2", "Search later", "priority: P2", "group: search"),
		"c.md": plan("3", "Search first", "priority: P0", "group: search"),
		"d.md": plan("4", "Billing none", "group: billing"),
		// The P0 plan waits on the P3 one, which stays among the P3 plans.
		"e.md": plan("5", "Billing last", "priority: P3", "group: billing"),
		"f.md": plan("6", "Billing middle", "priority: P2", "group: billing"),
		"g.md": plan("7", "Billing first", "priority: P0", "group: billing", "depends_on: [p-55555555]"),
	})
	want := []string{"g.md", "f.md", "e.md", "d.md", "c.md", "b.md", "a.md"}
	var overview api.Overview
	decode(t, holds(t, root, nil, "list", "--dir", ".", "--json"), &overview)
	var got []string
	for _, p := range overview.Plans {
		got = append(got, p.Path)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("got %q, want %q", got, want)
	}
	text := holds(t, root, []string{"billing\n  P0  g.md", "search\n  P0  c.md", "(no group)\n  --  a.md", "  P3  e.md"},
		"list", "--dir", ".")
	at := 0
	for _, path := range want {
		next := strings.Index(text, "  "+path+"  ")
		if next < at {
			t.Errorf("%s is out of order:\n%s", path, text)
		}
		at = next
	}
}

func TestPlansThatWereNotSearchedForWork(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a.md": badRecord(t, "1"), "b.md": front("2") + "# B\n\n" + steps(" ")})
	holds(t, root, []string{"in progress: none (1 plan that cannot be read was not searched)\n"}, "list", "--dir", ".")
	put(t, root+"/b.md", front("2")+"# B\n\n"+steps("/"))
	put(t, root+"/c.md", badRecord(t, "3"))
	holds(t, root, []string{"in progress (2 plans that cannot be read were not searched)\n  b.md"}, "list", "--dir", ".")
}

// A parked plan's steps cannot be closed (STA-7), so none is said to need it.
func TestAParkedPlanNeedsNothing(t *testing.T) {
	t.Parallel()

	content := front("1") + "# A\n\n## Gated\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] a\n\n## Plain\n\n- [x] b\n\n"
	park := plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}
	root := tree(t, map[string]string{"a.md": recorded(t, content, park)})
	got := holds(t, root, []string{"parked: later\n"}, "list", "a", "--dir", ".")
	if strings.Contains(got, "needs") {
		t.Errorf("a parked plan needs something:\n%s", got)
	}
}

func TestTheGateFactsOfTextAndJSON(t *testing.T) {
	t.Parallel()

	content := front("1", "repos: [app]", "gates: [make]") + "# A\n\n## Step\n\n- [x] a\n\n" +
		"## Odd\n\n```ratchet\nbogus: 1\n```\n\n- [ ] b\n\n"
	row := func(exit int) plan.Row {
		return plan.Row{
			Event: plan.EventGate, Step: "Step", Run: "make", Repo: "app", Dir: ".", Exit: &exit,
			Before: sameTree(), After: sameTree(),
		}
	}
	closing := plan.Row{
		Event: plan.EventClose, Step: "Step", Trees: sameTree(), Acks: []string{},
		Relied: []plan.Relied{{
			Run:    "make",
			Repo:   "app",
			Dir:    ".",
			Step:   stepID(t, content, "Step"),
			At:     at(0),
			Reused: true,
		}},
	}
	root := tree(t, map[string]string{"a.md": recorded(t, content, row(0), closing, row(1))})
	// A later run failed, and the close still reused a pass.
	holds(t, root, []string{
		"(exit 1)  the latest close reused an earlier pass\n",
		"  gate unknown: line ",
		"\n  fix: ratchet check a.md --dir .\n",
	}, "list", "a", "--dir", ".")
}

func TestTheCountsUnderAFilter(t *testing.T) {
	t.Parallel()

	done := func(digit, group string) string {
		return recorded(t, front(digit, "group: "+group)+"# Done\n\n"+steps("x"), closed("Step 1"))
	}
	root := tree(t, map[string]string{
		"a.md": front("1", "group: x") + "# A\n\n" + steps(" "),
		"b.md": front("2", "group: y") + "# B\n\n" + steps(" "),
		"c.md": done("3", "x"),
		"d.md": done("4", "y"),
	})
	// --all shows the one finished plan of the group, and not the other.
	holds(t, root, []string{"2 open, 1 finished not shown (--all shows them), 2 not matching the filter not shown"},
		"list", "--group", "x", "--dir", ".")
	var overview api.Overview
	decode(t, holds(t, root, nil, "list", "--group", "x", "--dir", ".", "--json"), &overview)
	if overview.Open != 2 || overview.Hidden.Finished != 1 || overview.Hidden.Filtered != 2 {
		t.Errorf("got %d open, %+v", overview.Open, overview.Hidden)
	}
}

func TestAFlagGivenTwice(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"list", "--dir", "nope", "--dir", "d"},
		{"list", "--all", "--all"},
		{"list", "-m", "a", "--message=b"},
	} {
		fails(t, tree(t, nil), 2, []string{"is given twice", "fix: ratchet --help\n"}, args...)
	}
}

func TestAPathIsPrintedOnce(t *testing.T) {
	t.Parallel()

	root := tree(t, nil)
	if err := os.Mkdir(root+"/locked", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root+"/locked", 0o755) })
	for _, args := range [][]string{{"list", "--dir", "nope"}, {"list", "--dir", "locked"}, {"list", "--plan", "nope.md"}} {
		got := command(root, args...)
		name := root + "/" + args[2]
		if got.code != 1 || strings.Count(got.stderr, name) != 1 {
			t.Errorf("ratchet %q = %d:\n%s", args, got.code, got.stderr)
		}
	}
	var document api.ErrorDocument
	got := command(root, "list", "--dir", "nope", "--json")
	if err := json.Unmarshal([]byte(got.stdout+got.stderr), &document); err != nil || document.Error.Path != root+"/nope" {
		t.Errorf("got %v: %q %q", err, got.stdout, got.stderr)
	}
}

// A path that would climb out of the working directory is written from the root.
func TestAPlanAboveTheWorkingDirectory(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"plans/a.md": badRecord(t, "1"), "work/": ""})
	got := command(root+"/work", "list", "a", "--dir", "../plans")
	if !strings.HasPrefix(got.stderr, "ratchet: "+root+"/plans/a.md:") {
		t.Errorf("got %q", got.stderr)
	}
}

func sameTree() map[string]*string {
	tree := "t"
	return map[string]*string{"app": &tree}
}
