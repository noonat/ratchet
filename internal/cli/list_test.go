package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// overview is a workspace with two groups, an ungrouped plan, a finished plan
// and a parked one.
func overview(t *testing.T) (root, exportTodo, indexTodo string) {
	t.Helper()
	export := front("1", "priority: P1", "group: billing", "depends_on: [p-33333333]") +
		"# Export invoices as CSV\n\n" + steps("x", "x", "/", " ")
	export = recorded(t, export, closed("Step 1"), closed("Step 2"))
	refunds := front("2", "priority: P2", "group: billing") + "# Refund flow\n\n" + steps(" ", " ", " ")
	refunds = recorded(t, refunds, ready(t, refunds))
	ledger := front("3", "priority: P2", "group: billing") + "# Ledger rewrite\n\n" + steps("x", " ")
	ledger = recorded(t, ledger, closed("Step 1"))
	index := front("4", "priority: P1", "group: search") + "# Rebuild the index\n\n" + steps("/", " ")
	synonyms := front("5", "priority: P3", "group: search") + "# Synonym support\n\n" + steps(" ")
	tidy := front("6", "priority: P0") + "# Tidy up\n\n" + steps(" ")
	done := recorded(t, front("7")+"# Old work\n\n"+steps("x"), closed("Step 1"))
	shelved := recorded(t, front("8")+"# Shelved\n\n"+steps(" "),
		plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "later"})
	root = tree(t, map[string]string{
		"ratchet.json":            `{"version": 1, "workspace": {"plans": ["plans"]}}`,
		"plans/014-export.md":     export,
		"plans/015-refunds.md":    refunds,
		"plans/016-ledger.md":     ledger,
		"plans/021-index.md":      index,
		"plans/022-synonyms.md":   synonyms,
		"plans/030-tidy.md":       tidy,
		"plans/done/001-old.md":   done,
		"plans/done/002-shelf.md": shelved,
	})
	return root, todoID(t, export, "Todo 3"), todoID(t, index, "Todo 1")
}

func TestTheOverview(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-10/1")
	testutil.Covers(t, "STA-10/2")
	testutil.Covers(t, "STA-10/3")
	testutil.Covers(t, "ORD-14/2")
	testutil.Covers(t, "ORD-16/1")
	testutil.Covers(t, "STA-7/4")

	root, exportTodo, indexTodo := overview(t)
	inProgress := "in progress\n" +
		"  014-export.md  Step 3  " + exportTodo + "  Todo 3\n" +
		"  021-index.md  Step 1  " + indexTodo + "  Todo 1\n"
	// Refunds is ready, not started and not waiting, so it has no flag.
	billing := "\nbilling\n" +
		"  P1  014-export.md  Export invoices as CSV  working  2/4  never approved, waiting on Ledger rewrite (1/2)\n" +
		"  P2  015-refunds.md  Refund flow  ready  0/3\n" +
		"  P2  016-ledger.md  Ledger rewrite  working  1/2  never approved\n"
	search := "search\n" +
		"  P1  021-index.md  Rebuild the index  working  0/2  never approved\n" +
		"  P3  022-synonyms.md  Synonym support  draft  0/1\n"
	ungrouped := "(no group)\n" +
		"  P0  030-tidy.md  Tidy up  draft  0/1\n"
	prints(t, root,
		"6 open, 1 finished and 1 parked not shown (--all shows them)\n\n"+inProgress+billing+search+ungrouped,
		"list")
	prints(t, root,
		"6 open\n\n"+inProgress+billing+search+ungrouped+
			"  --  done/001-old.md  Old work  finished  1/1\n"+
			"  --  done/002-shelf.md  Shelved  parked  0/1\n",
		"list", "--all")
}

func TestTheFiltersOfTheOverview(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-14/1")
	testutil.Covers(t, "ORD-14/3")
	testutil.Covers(t, "ORD-16/2")

	root := tree(t, map[string]string{
		"a.md": front("1", "priority: P0", "group: billing") + "# A\n\n" + steps(" "),
		"b.md": front("2", "priority: P1", "group: search") + "# B\n\n" + steps(" "),
		"c.md": front("3", "priority: P2", "group: billing") + "# C\n\n" + steps(" "),
		"d.md": front("4") + "# D\n\n" + steps(" "),
	})
	prints(t, root,
		"4 open, 2 not matching the filter not shown (leave out --group and --priority)\n\n"+
			"in progress: none\n\n"+
			"billing\n  P0  a.md  A  draft  0/1\nsearch\n  P1  b.md  B  draft  0/1\n",
		"list", "--dir", ".", "--priority", "p1")
	prints(t, root,
		"4 open, 2 not matching the filter not shown (leave out --group and --priority)\n\n"+
			"in progress: none\n\n"+
			"billing\n  P0  a.md  A  draft  0/1\n  P2  c.md  C  draft  0/1\n",
		"list", "--group=billing", "--dir", ".")

	// A lowercase level in a plan is an error, unlike on the command line.
	put(t, root+"/e.md", front("5", "priority: p1")+"# E\n\n"+steps(" "))
	holds(t, root, []string{"e.md  cannot be read: line 4: ", "P0, P1, P2"}, "list", "--dir", ".", "--priority", "P0")

	fails(t, root, 2, []string{`"P4" is not a priority; give P0, P1, P2 or P3`}, "list", "--dir", ".", "--priority", "P4")
	fails(t, root, 2, []string{"--group filters the overview, and a plan is named"}, "list", "a", "--group", "x")
	fails(t, root, 2, []string{"--priority filters the overview, and a plan is named"}, "list", "a", "--priority", "P1")
}

// Neither a filter nor the hiding of finished and parked plans removes these.
func TestWhatIsNeverLeftOut(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "AGC-12/1")
	testutil.Covers(t, "AGC-12/2")

	files := map[string]string{
		"open-1.md": front("a") + "# One\n\n" + steps(" "),
		"open-2.md": front("b") + "# Two\n\n" + steps(" "),
	}
	for i := range 100 {
		n := string([]byte{byte('0' + i/100), byte('0' + i/10%10), byte('0' + i%10)})
		content := "---\nratchet: 1\nplan: p-00000" + n + "\n---\n\n# Done\n\n" + steps("x")
		files["done-"+n+".md"] = recorded(t, content, closed("Step 1"))
	}
	root := tree(t, files)
	prints(t, root,
		"2 open, 100 finished not shown (--all shows them)\n\n"+
			"in progress: none\n\n"+
			"  --  open-1.md  One  draft  0/1\n  --  open-2.md  Two  draft  0/1\n",
		"list", "--dir", ".")

	root = tree(t, map[string]string{
		"done.md":   files["done-001.md"],
		"broken.md": "---\nratchet: 1\nplan: p-99999999\n\tbad: [\n---\n\n# Broken\n",
	})
	got := holds(t, root, nil, "list", "--dir", ".", "--group", "nothing")
	want := "1 open, 1 not matching the filter not shown (leave out --group and --priority)\n\n" +
		"in progress: none (1 plan that cannot be read was not searched)\n\n  broken.md  cannot be read: line "
	if !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s", got)
	}
}

func TestAWrappedTodoIsIndented(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-12/3")

	content := front("1") + "# A\n\n## Step 1\n\n- [/] Stream the rows\n  as they are read\n  from the database\n"
	root := tree(t, map[string]string{"a.md": content})
	todo := todoID(t, content, "Stream the rows as they are read from the database")
	prints(t, root,
		"1 open\n\nin progress\n"+
			"  a.md  Step 1  "+todo+"  Stream the rows\n      as they are read\n      from the database\n"+
			"\n  --  a.md  A  working  0/1  never approved\n",
		"list", "--dir", ".")
	holds(t, root, []string{"    [/] " + todo + "  Stream the rows\n        as they are read\n        from the database\n"},
		"list", "a", "--dir", ".")
}

func TestWaitingAndBlockedAreDifferent(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-8/3")
	testutil.Covers(t, "ORD-10/1")
	testutil.Covers(t, "ORD-15/1")
	testutil.Covers(t, "ORD-16/4")
	testutil.Covers(t, "STA-7/3")

	blocked := recorded(t, front("3")+"# Blocked\n\n"+steps(" "),
		plan.Row{Event: plan.EventBlock, By: plan.RoleAgent, Step: "Step 1", Reason: "no key"})
	shelf := recorded(t, front("4")+"# Shelf\n\n"+steps(" "),
		plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "until May"})
	root := tree(t, map[string]string{
		// The P0 plan waits on the P3 one, in another group.
		"a.md": front("1", "priority: P0", "group: one", "depends_on: [p-22222222]") + "# Urgent\n\n" + steps(" "),
		"b.md": front("2", "priority: P3", "group: two") + "# Slow\n\n" + steps(" "),
		"c.md": blocked,
		"d.md": shelf,
		"e.md": front("5", "depends_on: [p-44444444, p-99999999]") + "# Parked on\n\n" + steps(" "),
	})
	// The two states differ in JSON too: what is waited on, and what is blocked.
	var overview api.Overview
	decode(t, holds(t, root, nil, "list", "--dir", ".", "--json"), &overview)
	states := map[string]string{}
	for _, p := range overview.Plans {
		states[p.Path] = fmt.Sprintf("waiting on %d, %d blocked", len(p.WaitingOn), p.Blocked)
	}
	if states["a.md"] != "waiting on 1, 0 blocked" || states["c.md"] != "waiting on 0, 1 blocked" {
		t.Errorf("got %q", states)
	}
	prints(t, root,
		"4 open, 1 parked not shown (--all shows them)\n\n"+
			"in progress: none\n\n"+
			"one\n  P0  a.md  Urgent  draft  0/1  waiting on Slow (0/1)\n"+
			"two\n  P3  b.md  Slow  draft  0/1\n"+
			"(no group)\n"+
			"  --  c.md  Blocked  working  0/1  never approved, 1 blocked\n"+
			"  --  e.md  Parked on  draft  0/1  waiting on Shelf (parked: until May), p-99999999 (no plan has this ID)\n"+
			"      warning: line 4: depends_on names \"p-99999999\", which matches no plan\n",
		"list", "--dir", ".")
}
