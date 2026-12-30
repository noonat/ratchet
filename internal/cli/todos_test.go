package cli

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// ids are the IDs of the plan of testdata/two_steps.md, made with the front
// matter of the digit.
type ids struct {
	a   string
	b   string
	c   string
	one string
	two string
}

func twoSteps(t *testing.T) (string, ids) {
	t.Helper()
	body := front("1") + source(t, "two_steps.md")
	return body, ids{
		a: todoID(t, body, "a"), b: todoID(t, body, "b"), c: todoID(t, body, "c"),
		one: stepID(t, body, "Step one"), two: stepID(t, body, "Step two"),
	}
}

// todoMarks returns the marks of the plan's todos, such as "x/ ".
func todoMarks(t *testing.T, path string) string {
	t.Helper()
	of := map[plan.State]string{
		plan.StateOpen: " ", plan.StateInProgress: "/", plan.StateDone: "x", plan.StateSkipped: "-",
	}
	var b strings.Builder
	for _, s := range plan.Parse([]byte(content(t, path))).Steps() {
		for _, todo := range s.Todos {
			b.WriteString(of[todo.State])
		}
	}
	return b.String()
}

// rows returns the rows of the event in the plan's record.
func rows(t *testing.T, path string, event plan.Event) []plan.Row {
	t.Helper()
	var found []plan.Row
	p := plan.Parse([]byte(content(t, path)))
	if len(p.Errors) > 0 {
		t.Fatalf("%s: %v", path, p.Errors)
	}
	for _, row := range p.Rows {
		if row.Event == event {
			found = append(found, row)
		}
	}
	return found
}

// results runs a command with --json and returns its exit code and results.
func results(t *testing.T, dir string, args ...string) (int, []api.Result) {
	t.Helper()
	got := command(dir, append(args, "--json")...)
	if got.stderr != "" {
		t.Errorf("ratchet %q wrote %q to standard error", args, got.stderr)
	}
	var document api.Results
	decode(t, got.stdout, &document)
	return got.code, document.Results
}

// refusedWhole runs a command with --json that is refused whole.
func refusedWhole(t *testing.T, dir string, args ...string) api.Refusal {
	t.Helper()
	got := command(dir, append(args, "--json")...)
	var document struct {
		Error api.Refusal `json:"error"`
	}
	decode(t, got.stdout, &document)
	if got.code != 1 {
		t.Errorf("ratchet %q exited %d", args, got.code)
	}
	return document.Error
}

// codes are the codes of the results' errors, and "" for one without.
func codes(results []api.Result) []api.Code {
	var found []api.Code
	for _, r := range results {
		code := api.Code("")
		if r.Error != nil {
			code = r.Error.Code
		}
		found = append(found, code)
		if r.OK != (r.Error == nil) {
			found = append(found, "ok disagrees")
		}
	}
	return found
}

const approvalNote = "starting this plan says that it was approved, and it is draft; " +
	"if it was not approved, stop and ask the user"

func TestStartDoneSkipAndReset(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-2/2")

	body, id := twoSteps(t)
	root := tree(t, map[string]string{"a.md": body})
	path := root + "/a.md"
	// One argument holds two IDs.
	prints(t, root, id.a+"  open -> in-progress  a.md\n  note: "+approvalNote+"\n"+
		id.b+"  open -> in-progress  a.md\n", "start", id.a+" "+id.b, "--dir", ".")
	if got := todoMarks(t, path); got != "// " {
		t.Fatalf("got %q", got)
	}
	// The second start of a plan has no note.
	prints(t, root, id.a+"  already in-progress, nothing changed  a.md\n", "start", id.a, "--dir", ".")
	prints(t, root, id.a+"  in-progress -> done  a.md\n", "done", id.a+","+id.a, "--dir", ".")
	prints(t, root, id.b+"  in-progress -> skipped  a.md\n", "skip", id.b, "-m", "not needed", "--dir", ".")
	prints(t, root, id.a+"  done -> open  a.md\n"+id.b+"  skipped -> open  a.md\n", "reset", id.a, id.b, "--dir", ".")
	if got := todoMarks(t, path); got != "   " {
		t.Fatalf("got %q", got)
	}
	// Starting a step starts its open todos, and says which.
	code, got := results(t, root, "start", id.one, "--dir", ".")
	if code != 0 || len(got) != 1 || got[0].Kind != api.ItemKindStep || got[0].ID != id.one ||
		*got[0].Before != (api.ItemState{Status: "working"}) || *got[0].After != (api.ItemState{Status: "working"}) ||
		!slices.Equal(got[0].Notes, []string{"started " + id.a + " (a), " + id.b + " (b)"}) || todoMarks(t, path) != "// " {
		t.Errorf("got %d %+v %+v %+v %q", code, got, got[0].Before, got[0].After, todoMarks(t, path))
	}
	before := content(t, path)
	holds(t, root, []string{"already working, nothing changed", "note: no todo in the step is open"}, "start", id.one, "--dir", ".")
	if content(t, path) != before {
		t.Errorf("a repeat changed the file")
	}
	if found := rows(t, path, plan.EventStart); len(found) != 1 || found[0].Step != id.one ||
		found[0].By != plan.RoleRatchet || found[0].Title != "Step one" || len(found[0].Trees) != 0 {
		t.Errorf("got %+v", found)
	}
}

// inState is a plan of testdata/two_steps.md with the todo a in the state, and
// its step closed by a row where asked.
func inState(t *testing.T, state plan.State, stepClosed bool) (root string, id ids) {
	t.Helper()
	body, id := twoSteps(t)
	mark := map[plan.State]string{
		plan.StateOpen: " ", plan.StateInProgress: "/", plan.StateDone: "x", plan.StateSkipped: "-",
	}[state]
	body = strings.Replace(body, "- [ ] a", "- ["+mark+"] a", 1)
	var record []plan.Row
	if state == plan.StateSkipped {
		record = append(record, plan.Row{
			Event: plan.EventSkip, By: plan.RoleUser, Step: "Step one", Todo: id.a, Text: "a", Reason: "no",
		})
	}
	if stepClosed {
		record = append(record, closed("Step one"))
	}
	if record != nil {
		body = recorded(t, body, record...)
	}
	return tree(t, map[string]string{"a.md": body}), id
}

// Every cell of the table of FMT-8, in a step that is open and in one that is
// closed, and each command again after it.
func TestEveryChangeOfATodo(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-7/4")
	testutil.Covers(t, "FMT-7/5")
	testutil.Covers(t, "STA-4/1")
	testutil.Covers(t, "FMT-8/1")

	const unchanged = plan.State(-1)
	for _, c := range []struct {
		command string
		from    plan.State
		to      plan.State
		code    api.Code
		fix     []string
		// closed is the code in a closed step, and "" where nothing changes.
		closed api.Code
	}{
		{
			command: "start",
			from:    plan.StateOpen,
			to:      plan.StateInProgress,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
		{
			command: "start",
			from:    plan.StateInProgress,
			to:      unchanged,
			code:    "",
			fix:     nil,
			closed:  "",
		},
		{
			command: "start",
			from:    plan.StateDone,
			to:      unchanged,
			code:    api.CodeTodoFinished,
			fix:     []string{"reset"},
			closed:  api.CodeStepClosed,
		},
		{
			command: "start",
			from:    plan.StateSkipped,
			to:      unchanged,
			code:    api.CodeTodoFinished,
			fix:     []string{"reset"},
			closed:  api.CodeStepClosed,
		},
		{
			command: "done",
			from:    plan.StateOpen,
			to:      unchanged,
			code:    api.CodeTodoNotStarted,
			fix:     []string{"start"},
			closed:  api.CodeStepClosed,
		},
		{
			command: "done",
			from:    plan.StateInProgress,
			to:      plan.StateDone,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
		{
			command: "done",
			from:    plan.StateDone,
			to:      unchanged,
			code:    "",
			fix:     nil,
			closed:  "",
		},
		{
			command: "done",
			from:    plan.StateSkipped,
			to:      unchanged,
			code:    api.CodeTodoFinished,
			fix:     []string{"reset"},
			closed:  api.CodeStepClosed,
		},
		{
			command: "skip",
			from:    plan.StateOpen,
			to:      plan.StateSkipped,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
		{
			command: "skip",
			from:    plan.StateInProgress,
			to:      plan.StateSkipped,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
		{
			command: "skip",
			from:    plan.StateDone,
			to:      unchanged,
			code:    api.CodeSkipDone,
			fix:     []string{"reset", "skip"},
			closed:  api.CodeStepClosed,
		},
		{
			command: "skip",
			from:    plan.StateSkipped,
			to:      unchanged,
			code:    "",
			fix:     nil,
			closed:  "",
		},
		{
			command: "reset",
			from:    plan.StateOpen,
			to:      unchanged,
			code:    "",
			fix:     nil,
			closed:  "",
		},
		{
			command: "reset",
			from:    plan.StateInProgress,
			to:      plan.StateOpen,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
		{
			command: "reset",
			from:    plan.StateDone,
			to:      plan.StateOpen,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
		{
			command: "reset",
			from:    plan.StateSkipped,
			to:      plan.StateOpen,
			code:    "",
			fix:     nil,
			closed:  api.CodeStepClosed,
		},
	} {
		for _, inClosed := range []bool{false, true} {
			root, id := inState(t, c.from, inClosed)
			path := root + "/a.md"
			args := []string{c.command, id.a, "--dir", "."}
			if c.command == "skip" {
				args = append(args, "-m", "why not")
			}
			code, to := c.code, c.to
			if inClosed && c.closed != "" {
				code, to = c.closed, unchanged
			}
			label := fmt.Sprintf("%s from %d, closed %v", c.command, c.from, inClosed)
			before := content(t, path)
			exit, got := results(t, root, args...)
			want := 0
			if code != "" {
				want = 1
			}
			if exit != want || !slices.Equal(codes(got), []api.Code{code}) {
				t.Errorf("%s: got %d %q %+v", label, exit, codes(got), got[0].Error)
				continue
			}
			// A skip of a skipped todo appends a row in an open step, and nothing
			// else changes a file without changing the mark.
			if c.command == "skip" && c.from == plan.StateSkipped {
				if added := len(rows(t, path, plan.EventSkip)) - 1; added != map[bool]int{false: 1}[inClosed] {
					t.Errorf("%s added %d rows", label, added)
				}
			}
			after := plan.Parse([]byte(content(t, path))).Steps()[0].Todos[0].State
			switch {
			case to == unchanged && content(t, path) != before && (c.command != "skip" || code != "" || inClosed):
				t.Errorf("%s changed the file:\n%s", label, content(t, path))
			case to != unchanged && after != to:
				t.Errorf("%s: got the state %d", label, after)
			}
			if code != "" && !inClosed {
				var fixed []string
				for _, fix := range got[0].Error.Fix {
					fixed = append(fixed, strings.Fields(fix)[1])
					if !strings.HasSuffix(fix, " --dir .") || !strings.Contains(fix, id.a) {
						t.Errorf("%s: got the fix %q", label, fix)
					}
				}
				if !slices.Equal(fixed, c.fix) {
					t.Errorf("%s: got the fixes %q", label, got[0].Error.Fix)
				}
			}
			if code == api.CodeStepClosed {
				reopen := "ratchet plan append reopen " + id.one + " -m <reason> --dir ."
				if !slices.Equal(got[0].Error.Fix, []string{reopen}) {
					t.Errorf("%s: got the fixes %q", label, got[0].Error.Fix)
				}
			}
			// The same command again changes nothing, except that a skip of a
			// skipped todo in an open step records its reason again.
			before = content(t, path)
			records := 0
			if c.command == "skip" && code == "" && !inClosed {
				records = 1
			}
			had := len(rows(t, path, plan.EventSkip))
			again, _ := results(t, root, args...)
			if again != want || (records == 0) != (content(t, path) == before) || len(rows(t, path, plan.EventSkip)) != had+records {
				t.Errorf("%s, repeated: got %d\n%s", label, again, content(t, path))
			}
		}
	}
}

// A [-] todo with no skip row gets one, in a closed step too, and so does a
// skipped todo that was reworded.
func TestSkipAddsTheMissingRow(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-7/7")

	body, id := twoSteps(t)
	body = recorded(t, strings.Replace(body, "- [ ] a", "- [-] a", 1), closed("Step one"))
	root := tree(t, map[string]string{"a.md": body})
	_, got := results(t, root, "skip", id.a, "-m", "why", "--dir", ".", "--by", "user")
	found := rows(t, root+"/a.md", plan.EventSkip)
	if !got[0].OK || len(found) != 1 || found[0].Todo != id.a || found[0].Reason != "why" || found[0].By != plan.RoleUser {
		t.Fatalf("got %+v %+v", got, found)
	}

	body, _ = twoSteps(t)
	root = tree(t, map[string]string{"a.md": body})
	holds(t, root, nil, "skip", todoID(t, body, "a"), "-m", "why", "--dir", ".")
	put(t, root+"/a.md", strings.Replace(content(t, root+"/a.md"), "[-] a\n", "[-] a, reworded\n", 1))
	reworded := todoID(t, content(t, root+"/a.md"), "a, reworded")
	if got := command(root, "check", "--dir", "."); got.code != 1 {
		t.Fatalf("got %+v", got)
	}
	holds(t, root, nil, "skip", reworded, "-m", "why", "--dir", ".")
	holds(t, root, []string{"detached skips"}, "list", "a.md", "--dir", ".")
	if got := command(root, "check", "--dir", "."); got.code != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestSkipNeedsAReason(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-7/2")
	testutil.Covers(t, "FMT-7/3")

	body, id := twoSteps(t)
	root := tree(t, map[string]string{"a.md": body})
	refuses(t, root, 1, []string{"reason", "fix: ratchet skip " + id.a + " " + id.b + " -m <reason> --dir ."},
		"skip", id.a, id.b, "--dir", ".")
	refuses(t, root, 1, []string{"reason"}, "skip", id.a, "-m", "  ", "--dir", ".")
	if got := refusedWhole(t, root, "skip", id.a, "--dir", "."); got.Code != api.CodeReasonRequired {
		t.Errorf("got %+v", got)
	}
	holds(t, root, nil, "skip", id.a, "-m", "the export has no header", "--dir", ".")
	if todoID(t, content(t, root+"/a.md"), "a") != id.a {
		t.Errorf("the ID changed")
	}
	holds(t, root, []string{"the export has no header"}, "list", "a.md", "--dir", ".")
	// Another skip records another reason, and the latest is shown.
	holds(t, root, []string{"already skipped, the new reason is recorded"}, "skip", id.a, "-m", "dropped", "--dir", ".")
	if len(rows(t, root+"/a.md", plan.EventSkip)) != 2 {
		t.Errorf("got %+v", rows(t, root+"/a.md", plan.EventSkip))
	}
	holds(t, root, []string{"dropped"}, "list", "a.md", "--dir", ".")
}

// Every ID is found before anything is written.
func TestAnIDThatIsNotFoundWritesNothing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-2/1")
	testutil.Covers(t, "ID-6/1")
	testutil.Covers(t, "ID-6/2")

	body, id := twoSteps(t)
	root := tree(t, map[string]string{
		"ratchet.json": workspaceOfPlans, "plans/a.md": body, "plans/o.md": front("2") + "# O\n\n" + steps(" "),
	})
	refuses(t, root, 1, []string{"t-000000", "fix: ratchet list\n"}, "done", id.a, "t-000000")
	refuses(t, root, 1, []string{"fix: ratchet list --dir plans\n"}, "done", id.a, "t-000000", "--dir", "plans")
	// Where the plan is known, the command that shows its IDs is printed.
	refuses(t, root, 1, []string{"fix: ratchet list a.md\n"}, "done", planID("1")+":t-000000")
	refuses(t, root, 1, []string{"fix: ratchet list a.md --plan plans/a.md\n"}, "done", "t-000000", "--plan", "plans/a.md")
	if got := refusedWhole(t, root, "done", "t-000000"); got.Code != api.CodeUnknownID {
		t.Errorf("got %+v", got)
	}

	// The ID changes when the text does.
	put(t, root+"/plans/a.md", strings.Replace(body, "- [ ] a\n", "- [ ] a, edited\n", 1))
	refuses(t, root, 1, []string{"an ID changes when the text", "fix: ratchet list --dir plans\n"},
		"done", id.a, "--dir", "plans")

	refuses(t, root, 1, []string{"reset takes the IDs of todos, which start with t-", id.one, "starts with s-"},
		"reset", id.one)
	if got := refusedWhole(t, root, "skip", id.one, "-m", "x"); got.Code != api.CodeWrongKind {
		t.Errorf("got %+v", got)
	}
}

// A plan that is read only for a dependency is not searched, and one that
// cannot be read at all is named.
func TestWhereAnIDIsLookedFor(t *testing.T) {
	t.Parallel()

	other := front("2") + "# B\n\n" + steps("/")
	root := tree(t, map[string]string{
		"p/a.md": front("1", "depends_on: ["+planID("2")+"]") + "# A\n\n" + steps(" "),
		"p/b.md": other, "p/c.md": "---\nratchet: 1\nbogus\n---\n",
	})
	refuses(t, root, 1, []string{"no item in the scope"}, "done", todoID(t, other, "Todo 1"), "--plan", "p/a.md")
	refuses(t, root, 1, []string{"cannot be read and were not searched: c.md"}, "done", "t-000000", "--dir", "p")
}

// The overview shows no ID of a todo that is not in progress, so the plan is
// named where one plan is all it can be.
func TestTheListOfAMissedIDNamesThePlan(t *testing.T) {
	t.Parallel()

	body, id := twoSteps(t)
	one := tree(t, map[string]string{"p/a.md": body})
	for _, args := range [][]string{{"done", "t-000000"}, {"skip", id.one, "-m", "x"}, {"reset", planID("1") + ":" + id.one}} {
		refuses(t, one, 1, []string{"fix: ratchet list a.md --dir p\n"}, append(args, "--dir", "p")...)
	}
	// A step's ID shows which plan is meant.
	two := tree(t, map[string]string{"p/a.md": body, "p/o.md": front("2") + "# O\n\n" + steps(" ")})
	refuses(t, two, 1, []string{"fix: ratchet list a.md --dir p\n"}, "reset", id.one, "--dir", "p")
	refuses(t, two, 1, []string{"fix: ratchet list --dir p\n"}, "done", "s-000000", "--dir", "p")
}

// Two plans with a todo whose ID collides, found by hashing texts until one
// does.
func TestAnIDOfTwoPlans(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-7/1")

	const batch = 4000
	body := func(digit, prefix string, from int) string {
		var b strings.Builder
		b.WriteString(front(digit) + "## S\n\n")
		for i := range batch {
			fmt.Fprintf(&b, "- [ ] %s%d\n", prefix, from+i)
		}
		return b.String()
	}
	todos := func(content string) []plan.Todo { return plan.Parse([]byte(content)).Steps()[0].Todos }
	seen := map[string]string{}
	for from := 0; from < 3*batch; from += batch {
		for _, todo := range todos(body("1", "x", from)) {
			seen[todo.ID] = todo.Text
		}
	}
	var id, first, second string
	for from := 0; id == ""; from += batch {
		if from > 200*batch {
			t.Fatal("no collision")
		}
		for _, todo := range todos(body("2", "y", from)) {
			if text, found := seen[todo.ID]; found {
				id, first, second = todo.ID, text, todo.Text
				break
			}
		}
	}
	one := front("1") + "# One\n\n## S\n\n- [/] " + first + "\n"
	two := front("2") + "# Two\n\n## S\n\n- [/] " + second + "\n"
	root := tree(t, map[string]string{"one.md": one, "two.md": two})
	refuses(t, root, 1, []string{planID("1") + ":" + id + " in one.md", planID("2") + ":" + id + " in two.md"},
		"done", id, "--dir", ".")
	if got := refusedWhole(t, root, "done", id, "--dir", "."); got.Code != api.CodeAmbiguous || len(got.Items) != 2 {
		t.Errorf("got %+v", got)
	}
	holds(t, root, nil, "done", planID("2")+":"+id, "--dir", ".")
	if content(t, root+"/one.md") != one || todoMarks(t, root+"/two.md") != "x" {
		t.Errorf("got %q and %q", todoMarks(t, root+"/one.md"), todoMarks(t, root+"/two.md"))
	}

	// A printed command keeps the plan's ID, without which it would be refused.
	_, got := results(t, root, "start", planID("2")+":"+id, "--dir", ".")
	fix := strings.Fields(got[0].Error.Fix[0])
	if want := []string{"ratchet", "reset", planID("2") + ":" + id, "--dir", "."}; !slices.Equal(fix, want) {
		t.Fatalf("got %q", fix)
	}
	holds(t, root, nil, fix[1:]...)
	put(t, root+"/two.md", recorded(t, two, closed("S")))
	_, got = results(t, root, "reset", planID("2")+":"+id, "--dir", ".")
	reopen := "ratchet plan append reopen " + planID("2") + ":" + stepID(t, two, "S") + " -m <reason> --dir ."
	if !slices.Equal(got[0].Error.Fix, []string{reopen}) {
		t.Errorf("got %q", got[0].Error.Fix)
	}
}

// One todo refused does not stop the rest.
func TestOneRefusedTodo(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-2/3")
	testutil.Covers(t, "AGC-13/2")

	body, id := twoSteps(t)
	body = strings.Replace(body, "- [ ] b", "- [x] b", 1)
	b := todoID(t, body, "b")
	root := tree(t, map[string]string{"a.md": body})
	got := command(root, "start", id.a, b, "--dir", ".")
	if got.code != 1 || !strings.Contains(got.stdout, id.a+"  open -> in-progress") ||
		!strings.Contains(got.stderr, "fix: ratchet reset "+b+" --dir .") ||
		strings.Contains(got.stdout, b) || todoMarks(t, root+"/a.md") != "/x " {
		t.Errorf("got %+v", got)
	}

	put(t, root+"/a.md", body)
	code, both := results(t, root, "start", id.a, b, "--dir", ".")
	if code != 1 || len(both) != 2 || both[0].ID != id.a || !both[0].OK || both[1].ID != b || both[1].OK {
		t.Errorf("got %d %+v", code, both)
	}

	// With every one refused, standard output is empty.
	got = command(root, "start", b, "--dir", ".")
	if got.code != 1 || got.stdout != "" {
		t.Errorf("got %+v", got)
	}
}

// A plan that cannot be written does not stop the others, and each result says
// what was done.
func TestOnePlanThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	one := front("1") + "# One\n\n" + steps(" ")
	two := front("2") + "# Two\n\n" + steps(" ")
	root := tree(t, map[string]string{"one.md": one, "two.md": two})
	if err := os.Chmod(root+"/one.md", 0o444); err != nil {
		t.Fatal(err)
	}
	a, b := todoID(t, one, "Todo 1"), todoID(t, two, "Todo 1")
	code, got := results(t, root, "start", a, b, "--dir", ".")
	if code != 1 || !slices.Equal(codes(got), []api.Code{api.CodeIO, ""}) || got[0].After != nil || got[0].Notes != nil ||
		content(t, root+"/one.md") != one || todoMarks(t, root+"/two.md") != "/" {
		t.Fatalf("got %d %+v", code, got)
	}
	if !strings.HasPrefix(got[0].Error.Message, a+": ") || !strings.Contains(got[0].Error.Message, "read-only") {
		t.Errorf("got %q", got[0].Error.Message)
	}
	// A todo that is refused keeps its refusal where the write fails.
	both := front("3") + "# Three\n\n" + steps(" ") + "## S\n\n- [x] y\n"
	put(t, root+"/three.md", both)
	if err := os.Chmod(root+"/three.md", 0o444); err != nil {
		t.Fatal(err)
	}
	_, got = results(t, root, "start", todoID(t, both, "Todo 1"), todoID(t, both, "y"), "--dir", ".")
	if !slices.Equal(codes(got), []api.Code{api.CodeIO, api.CodeTodoFinished}) {
		t.Errorf("got %q", codes(got))
	}
	// A command with nothing to write in the read-only plan succeeds.
	if text := command(root, "reset", a, b, "--dir", "."); text.code != 0 {
		t.Errorf("got %+v", text)
	}
}

// threeSteps is a plan of three steps, of which the first is closed.
func threeSteps(t *testing.T) (root, body string) {
	t.Helper()
	body = front("1") + "# A\n\n" + steps("x", " ", " ")
	body = recorded(t, body, closed("Step 1"))
	return tree(t, map[string]string{"a.md": body}), body
}

func TestTheOrderOfTheSteps(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-1/1")
	testutil.Covers(t, "AGC-13/4")

	root, body := threeSteps(t)
	second, third := todoID(t, body, "Todo 2"), todoID(t, body, "Todo 3")
	two := stepID(t, body, "Step 2")
	refuses(t, root, 1, []string{third, two + ` "Step 2"`, "1 todo to finish", "fix: ratchet list a.md --dir ."},
		"start", third, "--dir", ".")
	code, got := results(t, root, "start", third, "--dir", ".")
	if refusal := got[0].Error; code != 1 || refusal.Code != api.CodeOutOfOrder ||
		!slices.Equal(refusal.Fix, []string{"ratchet list a.md --dir ."}) || refusal.Items[0].ID != two {
		t.Errorf("got %+v", got)
	}
	refuses(t, root, 1, []string{"cannot be started"}, "start", stepID(t, body, "Step 3"), "--dir", ".")
	if got := refusedWhole(t, root, "start", "t-000000", "--dir", "."); got.Code != api.CodeUnknownID {
		t.Errorf("got %+v", got)
	}
	holds(t, root, nil, "start", second, "--dir", ".")
}

// Only a start is ordered.
func TestAResetBehindAnOpenStep(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-2/2")

	body := front("1") + "# A\n\n" + steps(" ", " ", "x")
	root := tree(t, map[string]string{"a.md": body})
	holds(t, root, nil, "reset", todoID(t, body, "Todo 3"), "--dir", ".")
	if got := todoMarks(t, root+"/a.md"); got != "   " {
		t.Errorf("got %q", got)
	}
}

// The refusal says what the first step that is not closed still needs.
func TestWhatAnEarlierStepNeeds(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-1/3")
	testutil.Covers(t, "ORD-3/1")

	checked := plan.Row{Event: plan.EventChecked, Step: "One", Relied: []plan.Relied{}, Trees: map[string]*string{}}
	for name, c := range map[string]struct {
		first string
		needs string
	}{
		"todos": {
			first: "- [ ] a\n- [/] b\n- [x] c\n",
			needs: "it has 2 todos to finish",
		},
		"a gate": {
			first: "```ratchet\ngates:\n  - run: make check\n    repo: app\n```\n\n- [x] a\n",
			needs: "its todos are finished, and it is waiting for a gate pass to close it",
		},
		"an ack": {
			first: "```ratchet\nacks: [looked, tried]\n```\n\n- [x] a\n",
			needs: "it is waiting for these acks from a user: looked, tried",
		},
		"neither": {
			first: "- [x] a\n",
			needs: "its todos are finished, and it has not been closed",
		},
	} {
		body := front("1", "repos: [app]") + "# A\n\n## One\n\n" + c.first + "\n## Two\n\n- [ ] z\n"
		z := todoID(t, body, "z")
		if name == "an ack" {
			body = recorded(t, body, checked)
		}
		root := tree(t, map[string]string{"a.md": body})
		got := command(root, "start", z, "--dir", ".")
		if got.code != 1 || !strings.Contains(got.stderr, "is not closed: "+c.needs+"\n") {
			t.Errorf("%s: got %+v", name, got)
		}
		if name != "todos" {
			// With every todo done, the refusal names the close (ORD-1).
			if !strings.Contains(got.stderr, "fix: ratchet done "+stepID(t, body, "One")+" --dir .\n") {
				t.Errorf("%s: refusal does not name the close: %s", name, got.stderr)
			}
		}
	}
}

func TestAStepThatIsStarted(t *testing.T) {
	t.Parallel()

	root, body := threeSteps(t)
	one, two := stepID(t, body, "Step 1"), stepID(t, body, "Step 2")
	refuses(t, root, 1, []string{"is closed", "ratchet plan append reopen " + one}, "start", one, "--dir", ".")
	holds(t, root, nil, "start", two, "--dir", ".")
	// Each step has its own start row.
	put(t, root+"/a.md", strings.Replace(content(t, root+"/a.md"), "- [/] Todo 2", "- [x] Todo 2", 1))
	holds(t, root, nil, "start", stepID(t, body, "Step 3"), "--dir", ".", "--out-of-order")
	if found := rows(t, root+"/a.md", plan.EventStart); len(found) != 2 {
		t.Errorf("got %+v", found)
	}
}

func TestSectionsThatAreNoSteps(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-1/2")
	testutil.Covers(t, "FMT-5/1")

	body := front("1") + source(t, "sections.md")
	root := tree(t, map[string]string{"a.md": recorded(t, body, closed("Step one"))})
	holds(t, root, nil, "start", todoID(t, body, "c"), "--dir", ".")
}

func TestAStartOutOfOrder(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-4/2")

	root, body := threeSteps(t)
	third, two := todoID(t, body, "Todo 3"), stepID(t, body, "Step 2")
	path := root + "/a.md"
	code, got := results(t, root, "start", third, "--dir", ".", "--out-of-order", "--by", "user", "--via", "boss")
	if code != 0 || !got[0].OK || todoMarks(t, path) != "x /" {
		t.Fatalf("got %d %+v", code, got)
	}
	found := rows(t, path, plan.EventOutOfOrder)
	if len(found) != 1 || found[0].Todo != third || !slices.Equal(found[0].Steps, []string{two}) || len(found[0].Plans) != 0 ||
		found[0].By != plan.RoleUser || found[0].Via != "boss" || found[0].Title != "Step 3" {
		t.Errorf("got %+v", found)
	}
	holds(t, root, []string{"started ahead of"}, "list", "a.md", "--dir", ".")
	before := content(t, path)
	holds(t, root, nil, "start", third, "--dir", ".", "--out-of-order")
	if content(t, path) != before {
		t.Errorf("a repeat changed the file")
	}
	// The mark goes when the skipped step closes.
	row, err := (plan.Row{
		At: at(9), Event: plan.EventClose, By: plan.RoleRatchet, Step: two, Title: "Step 2",
		Relied: []plan.Relied{}, Trees: map[string]*string{}, Acks: []string{},
	}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	put(t, path, strings.TrimSuffix(strings.Replace(before, "- [ ] Todo 2", "- [x] Todo 2", 1), "```\n")+row+"\n```\n")
	if got := holds(t, root, nil, "list", "a.md", "--dir", "."); strings.Contains(got, "started ahead of") {
		t.Errorf("got:\n%s", got)
	}

	// A start that was in order writes no such row.
	root, body = threeSteps(t)
	holds(t, root, nil, "start", todoID(t, body, "Todo 2"), "--dir", ".", "--out-of-order")
	if found := rows(t, root+"/a.md", plan.EventOutOfOrder); len(found) != 0 {
		t.Errorf("got %+v", found)
	}
}

func TestAWaitingPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-9/2")
	testutil.Covers(t, "ORD-9/1")
	testutil.Covers(t, "ORD-9/4")
	testutil.Covers(t, "ORD-15/2")

	dependency := front("2") + "# The exporter\n\n" + steps("x", "x", " ")
	dependency = recorded(t, dependency, closed("Step 1"), closed("Step 2"))
	waiting := front("1", "priority: P0", "depends_on: ["+planID("2")+"]") + "# A\n\n" + steps(" ")
	root := tree(t, map[string]string{"p/a.md": waiting, "p/b.md": dependency})
	todo := todoID(t, waiting, "Todo 1")
	refuses(t, root, 1, []string{`waiting on "The exporter" ` + planID("2"), "2 of 3"}, "start", todo, "--dir", "p")
	holds(t, root, nil, "start", todo, "--dir", "p", "--out-of-order")
	// Closing the third step meets the dependency, and the plain start
	// succeeds (ORD-9).
	third := todoID(t, dependency, "Todo 3")
	succeeded(t, command(root, "start", third, "--dir", "p"))
	succeeded(t, command(root, "done", third, "--dir", "p"))
	succeeded(t, command(root, "done", stepID(t, dependency, "Step 3"), "--dir", "p"))
	// Reset the todo first, so the plain start is a real start, not a
	// no-op on an in-progress todo (ORD-9).
	succeeded(t, command(root, "reset", todo, "--dir", "p"))
	holds(t, root, nil, "start", todo, "--dir", "p")
	found := rows(t, root+"/p/a.md", plan.EventOutOfOrder)
	if len(found) != 1 || !slices.Equal(found[0].Plans, []string{planID("2")}) || len(found[0].Steps) != 0 {
		t.Errorf("got %+v", found)
	}

	root = tree(t, map[string]string{"p/a.md": waiting})
	refuses(t, root, 1, []string{planID("2"), "the folder " + root + "/p", "wider scope"}, "start", todo, "--dir", "p")
	refuses(t, root, 1, []string{planID("2"), "the plans read for --plan", "wider scope"}, "start", todo, "--plan", "p/a.md")
}

func TestAParkedPlan(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n" + steps("/")
	body = recorded(t, body, plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "after the release"})
	root := tree(t, map[string]string{"a.md": body})
	id := todoID(t, body, "Todo 1")
	for _, args := range [][]string{{"start", id}, {"done", id}, {"skip", id, "-m", "x"}, {"reset", id}, {"start", id, "--out-of-order"}} {
		args = append(args, "--dir", ".")
		if code, got := results(t, root, args...); code != 1 || !slices.Equal(codes(got), []api.Code{api.CodeParked}) ||
			!strings.Contains(got[0].Error.Message, "after the release") || content(t, root+"/a.md") != body ||
			!slices.Equal(got[0].Error.Fix, []string{"ratchet plan append unpark a.md --dir ."}) {
			t.Errorf("%q: got %d %+v", args, code, got)
		}
	}
}

func TestOnlyAPlanThatIsNotReadyHasTheNote(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-7/1")

	body, id := twoSteps(t)
	draft := tree(t, map[string]string{"a.md": body})
	got := command(draft, "start", id.a, "--dir", ".")
	if got.code != 0 || strings.Count(got.stdout, "note: ") != 1 || !strings.Contains(got.stdout, approvalNote) {
		t.Errorf("got %+v", got)
	}
	if got := command(draft, "start", id.b, "--dir", "."); got.code != 0 || strings.Contains(got.stdout, "note: ") ||
		todoMarks(t, draft+"/a.md") != "// " {
		t.Errorf("got %+v", got)
	}

	// A plan whose prose alone was edited is still approved, and one whose
	// contract changed is not (STA-6).
	approved := recorded(t, body, ready(t, body))
	for name, c := range map[string]struct {
		content string
		note    bool
	}{
		"ready": {
			content: approved,
			note:    false,
		},
		"edited": {
			content: strings.Replace(approved, "# A\n", "# A\n\nMore words.\n", 1),
			note:    false,
		},
		"changed": {
			content: strings.Replace(approved, "## Step two\n", "## Step two\n\n```ratchet\nacks: [looked]\n```\n", 1),
			note:    true,
		},
	} {
		root := tree(t, map[string]string{"a.md": c.content})
		got := command(root, "start", id.a, "--dir", ".")
		if got.code != 0 || strings.Contains(got.stdout, "note: ") != c.note {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestAPlanThatCannotBeWorked(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/1")
	testutil.Covers(t, "ID-2/1")

	body := front("1") + "# A\n\n" + steps(" ")
	id := todoID(t, body, "Todo 1")
	root := tree(t, map[string]string{"a.md": front("1", "priorty: P1") + "# A\n\n" + steps(" ")})
	refuses(t, root, 1, []string{"a.md:4: ", "priorty"}, "start", id, "--dir", ".")

	// A copy.
	root = tree(t, map[string]string{"a.md": body, "b.md": body})
	holds(t, root, []string{"a.md has the plan ID p-11111111 too", "b.md has the plan ID p-11111111 too"}, "list", "--dir", ".")
	for _, name := range []string{id, planID("1") + ":" + id} {
		refuses(t, root, 1, []string{"has the plan ID p-11111111 too"}, "start", name, "--dir", ".")
		if got := refusedWhole(t, root, "start", name, "--dir", "."); got.Code != api.CodeDuplicatePlanID {
			t.Errorf("got %+v", got)
		}
	}
	if got := refusedWhole(t, root, "list", planID("1"), "--dir", "."); got.Code != api.CodeDuplicatePlanID {
		t.Errorf("got %+v", got)
	}
	put(t, root+"/b.md", strings.Replace(body, "plan: p-11111111\n", "", 1))
	result := inited(t, root, "b.md", "--dir", ".")
	if result.PlanID == planID("1") || result.After.Approval != "draft" {
		t.Errorf("got %+v", result)
	}
}

// with runs a command as a process that the test has made.
func with(p Process, dir string, args ...string) ran {
	var stdout, stderr strings.Builder
	p.Args, p.Dir, p.Stdout, p.Stderr = args, dir, &stdout, &stderr
	code := Run(p)
	return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func TestWhoRanACommand(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-3/2")
	testutil.Covers(t, "STA-3/3")
	testutil.Covers(t, "STA-3/4")

	_, terminal := openTerminal(t)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = read.Close(), write.Close() })
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = null.Close() })

	for name, c := range map[string]struct {
		stdin   *os.File
		environ []string
		args    []string
		by      plan.Role
		via     string
	}{
		"a terminal": {
			stdin:   terminal,
			environ: nil,
			args:    nil,
			by:      plan.RoleUser,
			via:     "",
		},
		"a terminal, other variables": {
			stdin:   terminal,
			environ: []string{"HOME=/x", "RATCHET_BYTES=1"},
			args:    nil,
			by:      plan.RoleUser,
			via:     "",
		},
		"a pipe": {
			stdin:   read,
			environ: nil,
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"the null device": {
			stdin:   null,
			environ: nil,
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"no standard input": {
			stdin:   nil,
			environ: nil,
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"CLAUDECODE": {
			stdin:   terminal,
			environ: []string{"CLAUDECODE=1"},
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"CLAUDECODE, empty": {
			stdin:   terminal,
			environ: []string{"CLAUDECODE="},
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"RATCHET_BY": {
			stdin:   terminal,
			environ: []string{"RATCHET_BY=agent"},
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"RATCHET_BY, another value": {
			stdin:   terminal,
			environ: []string{"RATCHET_BY=user"},
			args:    nil,
			by:      plan.RoleAgent,
			via:     "",
		},
		"--by user": {
			stdin:   read,
			environ: []string{"CLAUDECODE=1"},
			args:    []string{"--by", "user", "--via", "boss"},
			by:      plan.RoleUser,
			via:     "boss",
		},
		"--by agent": {
			stdin:   terminal,
			environ: nil,
			args:    []string{"--by=agent"},
			by:      plan.RoleAgent,
			via:     "",
		},
		"--via alone": {
			stdin:   read,
			environ: nil,
			args:    []string{"--via", "boss"},
			by:      plan.RoleAgent,
			via:     "boss",
		},
	} {
		body, id := twoSteps(t)
		root := tree(t, map[string]string{"a.md": body})
		p := Process{Env: c.environ}
		if c.stdin != nil {
			p.Stdin = c.stdin
		}
		got := with(p, root, append([]string{"skip", id.a, "-m", "x", "--dir", "."}, c.args...)...)
		found := rows(t, root+"/a.md", plan.EventSkip)
		if got.code != 0 || len(found) != 1 || found[0].By != c.by || found[0].Via != c.via {
			t.Errorf("%s: got %+v %+v", name, got, found)
		}
	}

	body, id := twoSteps(t)
	root := tree(t, map[string]string{"a.md": body})
	refuses(t, root, 2, []string{`--by is "ratchet"; give user or agent`}, "skip", id.a, "-m", "x", "--by", "ratchet", "--dir", ".")
}

// fingerprinted is a plan of two repositories in a workspace, and its fake git.
func fingerprinted(t *testing.T) (root, body string, fake *gitfake.Fake) {
	t.Helper()
	body = front("1", "repos: [app, lib]") + "# A\n\n" + steps(" ", " ")
	body = strings.Replace(body, "- [ ] Todo 1\n", "- [ ] Todo 1\n- [ ] Todo 1b\n", 1)
	root = tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app", "lib": "lib"}}}`,
		"plans/a.md":   body,
		"app/f":        "one\n",
		"lib/g":        "two\n",
	})
	fake = gitfake.New(t)
	fake.Init(root + "/app")
	fake.Init(root + "/lib")
	for repo, path := range map[string]string{"app": "f", "lib": "g"} {
		fake.Stage(root+"/"+repo, path)
		fake.CommitAll(root + "/" + repo)
	}
	return root, body, fake
}

// watched is a git that runs a function before each fingerprint, and can fail
// those of a folder.
type watched struct {
	git.Git
	before func()
	fail   map[string]error
	// options collects what each fingerprint was asked for.
	options *[]git.FingerprintOptions
}

func (w watched) Fingerprint(ctx context.Context, root string, o git.FingerprintOptions) (string, error) {
	if w.options != nil {
		*w.options = append(*w.options, o)
	}
	if w.before != nil {
		w.before()
	}
	if err := w.fail[root]; err != nil {
		return "", err
	}
	return w.Git.Fingerprint(ctx, root, o)
}

func TestTheStartRow(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-2/3")

	root, body, fake := fingerprinted(t)
	path := root + "/plans/a.md"
	first, second := todoID(t, body, "Todo 1"), todoID(t, body, "Todo 1b")
	got := with(Process{Git: fake, Env: []string{"CLAUDECODE=1"}}, root, "start", first)
	found := rows(t, path, plan.EventStart)
	if got.code != 0 || strings.Contains(got.stdout, "fingerprint") || len(found) != 1 || found[0].By != plan.RoleRatchet ||
		len(found[0].Trees) != 2 || found[0].Trees["app"] == nil || found[0].Trees["lib"] == nil ||
		*found[0].Trees["app"] == *found[0].Trees["lib"] {
		t.Fatalf("got %+v %+v", got, found)
	}
	// The row is of the first start in the step, and no more git runs for it.
	got = with(Process{Git: watched{Git: fake, before: func() { t.Error("git ran") }}}, root, "start", second)
	if got.code != 0 || len(rows(t, path, plan.EventStart)) != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestAStartWithoutAFingerprint(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		fail  error
		holds string
	}{
		"unmerged": {
			fail:  &git.UnmergedError{},
			holds: "unmerged",
		},
		"too slow": {
			fail:  context.DeadlineExceeded,
			holds: "deadline",
		},
		"any other": {
			fail:  errors.New("git broke"),
			holds: "git broke",
		},
	} {
		root, body, fake := fingerprinted(t)
		g := watched{Git: fake, fail: map[string]error{root + "/app": c.fail}}
		got := with(Process{Git: g}, root, "start", todoID(t, body, "Todo 1"))
		found := rows(t, root+"/plans/a.md", plan.EventStart)
		if got.code != 0 || !strings.Contains(got.stdout, "note: no fingerprint of app was recorded") ||
			!strings.Contains(got.stdout, c.holds) || len(found) != 1 || found[0].Trees["app"] != nil || found[0].Trees["lib"] == nil {
			t.Errorf("%s: got %+v %+v", name, got, found)
			continue
		}
		if _, named := found[0].Trees["app"]; !named {
			t.Errorf("%s: the row does not name app", name)
		}
	}
	// No git to be found.
	root, body, _ := fingerprinted(t)
	got := with(Process{Env: []string{"PATH="}}, root, "start", todoID(t, body, "Todo 1"))
	if got.code != 0 || strings.Count(got.stdout, "note: no fingerprint of ") != 2 {
		t.Errorf("got %+v", got)
	}
	// No workspace that maps the repositories.
	root = tree(t, map[string]string{"a.md": body})
	got = command(root, "start", todoID(t, body, "Todo 1"), "--dir", ".")
	if got.code != 0 || strings.Count(got.stdout, "note: no fingerprint of ") != 2 ||
		len(rows(t, root+"/a.md", plan.EventStart)) != 1 {
		t.Errorf("got %+v", got)
	}
}

// git is given the plan to leave out, and a time limit where the repository
// sets none.
func TestWhatAFingerprintIsAskedFor(t *testing.T) {
	t.Parallel()

	root, body, fake := fingerprinted(t)
	var asked []git.FingerprintOptions
	got := with(Process{Git: watched{Git: fake, options: &asked}}, root, "start", todoID(t, body, "Todo 1"))
	want := git.FingerprintOptions{Plan: root + "/plans/a.md", Timeout: 2 * time.Minute}
	if got.code != 0 || len(asked) != 2 || asked[0] != want || asked[1] != want {
		t.Errorf("got %+v %+v", got, asked)
	}
}

// Another process can change the plan while git runs, which is with no lock
// held. The change is seen by the rules of the start.
func TestAPlanChangedWhileGitRuns(t *testing.T) {
	t.Parallel()

	body := front("1", "repos: [app, lib]") + "# A\n\n" + steps("x", " ")
	body = recorded(t, body, closed("Step 1"))
	for name, c := range map[string]struct {
		theirs string
		code   api.Code
	}{
		"parked": {
			theirs: strings.Replace(body, "```ratchet-record\n", "```ratchet-record\n"+
				`{"at":"2026-03-02T00:00:00Z","event":"park","by":"user","reason":"later"}`+"\n", 1),
			code: api.CodeParked,
		},
		"a step reopened": {
			theirs: strings.Replace(body, "```\n",
				`{"at":"2026-03-02T00:00:00Z","event":"reopen","by":"user","step":"`+stepID(t, body, "Step 1")+
					`","title":"Step 1","reason":"wrong"}`+"\n```\n", 1),
			code: api.CodeOutOfOrder,
		},
		"finished": {
			theirs: strings.Replace(body, "- [ ] Todo 2", "- [x] Todo 2", 1),
			code:   api.CodeTodoFinished,
		},
		"reworded": {
			theirs: strings.Replace(body, "- [ ] Todo 2", "- [ ] Todo two", 1),
			code:   api.CodeIDChanged,
		},
		"not a plan": {
			theirs: "# Theirs\n",
			code:   api.CodeNotAPlan,
		},
		"broken": {
			theirs: strings.Replace(body, "plan:", "plna:", 1),
			code:   api.CodeUnreadablePlan,
		},
	} {
		root, _, fake := fingerprinted(t)
		path := root + "/plans/a.md"
		put(t, path, body)
		var once sync.Once
		g := watched{Git: fake, before: func() {
			once.Do(func() {
				put(t, path, c.theirs)
				// A command that writes in the folder runs, so its lock is free.
				if other := command(root, "plan", "init", "plans/new.md"); other.code != 0 {
					t.Errorf("%s: got %+v", name, other)
				}
			})
		}}
		got := with(Process{Git: g}, root, "start", todoID(t, body, "Todo 2"), "--json")
		var document api.Results
		decode(t, got.stdout, &document)
		if got.code != 1 || !slices.Equal(codes(document.Results), []api.Code{c.code}) || content(t, path) != c.theirs {
			t.Errorf("%s: got %s\n%s", name, got.stdout, content(t, path))
		}
	}
}

// A dependency is read again when the plan is written, so one that stopped
// being met since the command looked refuses the start.
func TestADependencyChangedWhileGitRuns(t *testing.T) {
	t.Parallel()

	root, _, fake := fingerprinted(t)
	body := front("1", "repos: [app, lib]", "depends_on: ["+planID("2")+"]") + "# A\n\n" + steps(" ")
	met := recorded(t, front("2")+"# B\n\n"+steps("x"), closed("Step 1"))
	put(t, root+"/plans/a.md", body)
	put(t, root+"/plans/b.md", met)
	g := watched{Git: fake, before: func() {
		put(t, root+"/plans/b.md", front("2")+"# B\n\n"+steps(" "))
	}}
	got := with(Process{Git: g}, root, "start", todoID(t, body, "Todo 1"))
	if got.code != 1 || !strings.Contains(got.stderr, "waiting on") || content(t, root+"/plans/a.md") != body {
		t.Errorf("got %+v", got)
	}
}

// Two commands at once that start two todos of a step write one start row, and
// one of them says that the start is an approval.
func TestStartsAtOnce(t *testing.T) {
	t.Parallel()

	for range 10 {
		body, id := twoSteps(t)
		root := tree(t, map[string]string{"a.md": body})
		var outputs [2]ran
		var group sync.WaitGroup
		for i, todo := range []string{id.a, id.b} {
			group.Add(1)
			go func() {
				defer group.Done()
				outputs[i] = command(root, "start", todo, "--dir", ".")
			}()
		}
		group.Wait()
		notes := strings.Count(outputs[0].stdout+outputs[1].stdout, "note: ")
		if outputs[0].code != 0 || outputs[1].code != 0 || notes != 1 || todoMarks(t, root+"/a.md") != "// " ||
			len(rows(t, root+"/a.md", plan.EventStart)) != 1 {
			t.Fatalf("got %+v", outputs)
		}
	}
}

// Nothing that the commands print says how a start out of order is asked for.
func TestNoOutputNamesTheOverride(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-4/1")

	const flag = "--out-of-order"
	root, body := threeSteps(t)
	third := todoID(t, body, "Todo 3")
	waiting := front("2", "depends_on: ["+planID("9")+"]") + "# W\n\n" + steps(" ")
	put(t, root+"/w.md", waiting)
	acked := front("3") + "# K\n\n## Step 1\n\n```ratchet\nacks: [looked]\n```\n\n- [x] k\n\n## Step 2\n\n- [ ] l\n"
	late := todoID(t, acked, "l")
	acked = recorded(t, acked, plan.Row{
		Event: plan.EventChecked, Step: "Step 1", Relied: []plan.Relied{}, Trees: map[string]*string{},
	})
	put(t, root+"/k.md", acked)
	// The last of these is a step that is waiting for an ack (ORD-3).
	holds(t, root, nil, "list", "k.md", "--dir", ".")
	if got := command(root, "start", late, "--dir", "."); !strings.Contains(got.stderr, "looked") {
		t.Errorf("got %+v", got)
	}
	for _, start := range []string{third, stepID(t, body, "Step 3"), todoID(t, waiting, "Todo 1"), late} {
		got := command(root, "start", start, "--dir", ".")
		if got.code != 1 || strings.Contains(got.stdout+got.stderr, flag) || !strings.Contains(got.stderr, "cannot be started") {
			t.Errorf("start %s = %+v", start, got)
		}
	}
	runs := [][]string{
		{"--help"},
		{flag},
		{flag, "start"},
		{flag + "=1", "start"},
		{flag, "list"},
		{"plan", flag},
		{"--version", flag},
		{"plan", "init", flag, "x.md"},
		{"start", third, flag, flag},
		{"start", flag + "=yes", third},
		{"start", flag, "--dir", "."},
		{"start", "t-000000", flag, "--dir", "."},
		{"start", third, flag, "--dir", "."},
		{"start", third, flag, "--dir", "."},
		{"list", "--dir", "."},
		{"list", "a.md", "--dir", "."},
		{"log", "a.md", "--dir", "."},
		{"check", "--dir", "."},
	}
	for _, name := range []string{"start", "done", "skip", "reset", "list", "check", "log"} {
		runs = append(runs, []string{name, "--help"}, []string{name, flag + "=1"})
		if name != "start" {
			runs = append(runs, []string{name, third, flag, "--dir", "."})
		}
	}
	for _, args := range runs {
		for _, args := range [][]string{args, append(slices.Clone(args), "--json")} {
			got := command(root, args...)
			if strings.Contains(got.stdout+got.stderr, flag) {
				t.Errorf("ratchet %q = %+v", args, got)
			}
		}
	}
	if found := rows(t, root+"/a.md", plan.EventOutOfOrder); len(found) != 1 {
		t.Errorf("the override did not run: %+v", found)
	}
}

func TestMistakesInTheCommands(t *testing.T) {
	t.Parallel()

	root := tree(t, nil)
	for _, name := range []string{"start", "done", "skip", "reset"} {
		fails(t, root, 2, []string{name + " needs an ID"}, name, "--dir", ".")
		fails(t, root, 2, []string{name + " needs an ID"}, name, " , ", "--dir", ".")
		holds(t, root, []string{"ratchet " + name}, name, "--help")
	}
	fails(t, root, 2, []string{`"--out-of-ordre"`}, "list", "--out-of-ordre")
}
