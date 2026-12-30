package status_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// The step of these has two commands and two acks, and its todos are closed.
var waitingBody = frontPrefix + section("One", "gates: [make check, make lint]\nacks: [a, b]", "x", "-")

// ready returns rows after which the step waits for both acks.
func ready(id string) []plan.Row {
	return []plan.Row{
		gate(id, 1, "make check"),
		gate(id, 2, "make lint"),
		checked(id, 3, pass(id, 1, "make check"), pass(id, 2, "make lint")),
	}
}

// Each row is added after a checked row and the ack a. The ones that void them
// leave the step working with both acks missing.
func TestRowsThatStopAnAckAndACheckedRowCounting(t *testing.T) {
	t.Parallel()

	id := idsOf(t, waitingBody)["One"]
	ended := func(how plan.Ended) plan.Row {
		r := failed(id, 9)
		r.Exit, r.Ended = nil, how
		return r
	}
	over := func(before, after map[string]*string) plan.Row {
		r := gate(id, 9, "make check")
		r.Before, r.After = before, after
		return r
	}
	other := func(r plan.Row) plan.Row {
		r.Step = "s-000000"
		return r
	}
	unready := plan.Row{At: stamp(9), Event: plan.EventUnready, By: plan.RoleUser}
	readyRow := plan.Row{At: stamp(9), Event: plan.EventReady, By: plan.RoleUser, Contract: "h1-a", Text: "h1-b"}
	park := plan.Row{At: stamp(9), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}
	unpark := plan.Row{At: stamp(9), Event: plan.EventUnpark, By: plan.RoleUser}
	start := row(plan.EventStart, plan.RoleRatchet, id, 9)

	tests := []struct {
		name  string
		row   plan.Row
		voids bool
	}{
		{
			name:  "a reopen",
			row:   reopen(id, 9, "again"),
			voids: true,
		},
		{
			name:  "a failure",
			row:   failed(id, 9),
			voids: true,
		},
		{
			name:  "a timeout",
			row:   ended("timed-out"),
			voids: true,
		},
		{
			name:  "a kill",
			row:   ended("killed"),
			voids: true,
		},
		{
			name:  "a command not started",
			row:   ended("not-started"),
			voids: true,
		},
		{
			name:  "files that changed",
			row:   over(trees("api", "t1"), trees("api", "t2")),
			voids: true,
		},
		{
			name:  "a tree only before",
			row:   over(trees("api", "t1", "web", "null"), trees("api", "t1")),
			voids: true,
		},
		{
			name:  "a tree only after",
			row:   over(trees("api", "t1"), trees("api", "t1", "web", "w1")),
			voids: true,
		},
		{
			name:  "another repository after",
			row:   over(trees("web", "null"), trees("api", "null")),
			voids: true,
		},
		{
			name:  "a null before only",
			row:   over(trees("api", "null"), trees("api", "t1")),
			voids: true,
		},
		{
			name:  "a null after only",
			row:   over(trees("api", "t1"), trees("api", "null")),
			voids: true,
		},

		{
			name: "a pass",
			row:  gate(id, 9, "make check"),
		},
		{
			name: "a pass with no fingerprint",
			row:  over(trees("api", "null"), trees("api", "null")),
		},
		{
			name: "another step's reopen",
			row:  other(reopen(id, 9, "again")),
		},
		{
			name: "another step's failure",
			row:  other(failed(id, 9)),
		},
		{
			name: "a ready row",
			row:  readyRow,
		},
		{
			name: "an unready row",
			row:  unready,
		},
		{
			name: "a start",
			row:  start,
		},
		{
			name: "a close that is not backed",
			row:  closeRow(id, 9, []plan.Relied{pass(id, 8, "make check")}),
		},
		{
			name: "another ack",
			row:  ack(id, 9, "c"),
		},
		{
			name: "a block",
			row:  blockRow(id, 9, "stuck"),
		},
		{
			name: "an unblock",
			row:  unblock(id, 9),
		},
		{
			name: "a skip",
			row:  skip(id, 9, "t-000000"),
		},
		{
			name: "a start out of order",
			row:  ahead(id, 9, []string{"s-000000"}, nil),
		},
		{
			name: "a park",
			row:  park,
		},
		{
			name: "an unpark",
			row:  unpark,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			rows := append(ready(id), ack(id, 4, "a"), test.row)
			step := stepOf(t, with(t, waitingBody, rows...), "One")
			state, acks := status.StateWaitingForAcks, "a=given b=missing"
			if test.voids {
				state, acks = status.StateWorking, "a=missing b=missing"
			}
			if step.State != state || given(t, step) != acks {
				t.Errorf("%v, %s, want %v, %s", step.State, given(t, step), state, acks)
			}
		})
	}
}

// With two rows that void, it is the later one that an ack has to follow.
func TestAnAckCountsOnlyAfterTheLatestReopenOrFailure(t *testing.T) {
	t.Parallel()

	id := idsOf(t, waitingBody)["One"]
	for name, later := range map[string]plan.Row{"a reopen": reopen(id, 7, "again"), "a failure": failed(id, 7)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rows := append([]plan.Row{reopen(id, 1, "first"), failed(id, 2)}, ready(id)...)
			step := stepOf(t, with(t, waitingBody, append(rows, ack(id, 5, "a"), later)...), "One")
			if step.State != status.StateWorking || given(t, step) != "a=missing b=missing" {
				t.Errorf("%v, %s", step.State, given(t, step))
			}
		})
	}
}

// A checked row and an ack that come after the row that voided the earlier
// ones count.
func TestRowsAfterAReopenOrAFailureCount(t *testing.T) {
	t.Parallel()

	id := idsOf(t, waitingBody)["One"]
	for name, between := range map[string]plan.Row{"a reopen": reopen(id, 5, "again"), "a failure": failed(id, 5)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rows := append(ready(id), ack(id, 4, "a"), between, ack(id, 6, "b"))
			// The pass after the voiding row does not bring the checked row back.
			rows = append(rows, gate(id, 7, "make check"))
			step := stepOf(t, with(t, waitingBody, rows...), "One")
			if step.State != status.StateWorking || given(t, step) != "a=missing b=given" {
				t.Errorf("%v, %s", step.State, given(t, step))
			}
			rows = append(rows, checked(id, 8, pass(id, 7, "make check"), pass(id, 2, "make lint")))
			step = stepOf(t, with(t, waitingBody, rows...), "One")
			if step.State != status.StateWaitingForAcks || given(t, step) != "a=missing b=given" {
				t.Errorf("after a new checked row, %v, %s", step.State, given(t, step))
			}
		})
	}
}

func TestTheLatestAckThatCountsIsTheOneGiven(t *testing.T) {
	t.Parallel()

	id := idsOf(t, waitingBody)["One"]
	p := with(t, waitingBody, ack(id, 1, "a"), ack(id, 2, "a"))
	acks, err := stepOf(t, p, "One").Acks()
	if err != nil || len(acks) != 2 || acks[0].Given == nil || acks[0].Given.Line != p.Rows[1].Line {
		t.Errorf("%+v, %v", acks, err)
	}
}

func TestWhenAStepWaitsForAcks(t *testing.T) {
	t.Parallel()

	matter := func(marks ...string) string {
		return frontPrefix + section("One", "gates: [make check, make lint]\nacks: [a, b]", marks...)
	}
	id := idsOf(t, waitingBody)["One"]
	rows := ready(id)
	// The pass of make lint is another step's.
	reused := []plan.Row{
		gate(id, 1, "make check"),
		gate("s-000000", 2, "make lint"),
		checked(id, 3, pass(id, 1, "make check"), pass("s-000000", 2, "make lint")),
	}
	// entry has a gate row and a checked row whose second pass is not of the
	// step's second command.
	entry := func(f func(*plan.Row)) []plan.Row {
		other := gate(id, 2, "make lint")
		f(&other)
		named := pass(id, 2, other.Run)
		named.Repo, named.Dir = other.Repo, other.Dir
		row := checked(id, 3, pass(id, 1, "make check"), named)
		row.Trees = trees("api", "t1", "web", "t1")
		other.Before, other.After = row.Trees, row.Trees
		first := gate(id, 1, "make check")
		first.Before, first.After = row.Trees, row.Trees
		return []plan.Row{first, other, row}
	}

	tests := []struct {
		name  string
		body  string
		rows  []plan.Row
		state status.State
	}{
		{
			name:  "done and skipped todos",
			body:  waitingBody,
			rows:  rows,
			state: status.StateWaitingForAcks,
		},
		{
			name:  "an open todo",
			body:  matter("x", " "),
			rows:  rows,
			state: status.StateWorking,
		},
		{
			name:  "a todo in progress",
			body:  matter("x", "/"),
			rows:  rows,
			state: status.StateWorking,
		},
		{
			name:  "a reused pass",
			body:  waitingBody,
			rows:  reused,
			state: status.StateWaitingForAcks,
		},
		{
			name:  "one ack of two",
			body:  waitingBody,
			rows:  append(ready(id), ack(id, 4, "b")),
			state: status.StateWaitingForAcks,
		},
		{
			name:  "every ack",
			body:  waitingBody,
			rows:  append(ready(id), ack(id, 4, "b"), ack(id, 5, "a")),
			state: status.StateWorking,
		},
		{
			name:  "no checked row",
			body:  waitingBody,
			rows:  rows[:2],
			state: status.StateWorking,
		},
		// Only the latest checked row's passes count towards the gate.
		{
			name:  "a later checked row that covers part of the gate",
			body:  waitingBody,
			rows:  append(ready(id), checked(id, 4, pass(id, 1, "make check"))),
			state: status.StateWorking,
		},
		{
			name:  "another command",
			body:  waitingBody,
			rows:  entry(func(r *plan.Row) { r.Run = "make" }),
			state: status.StateWorking,
		},
		{
			name:  "another repository",
			body:  waitingBody,
			rows:  entry(func(r *plan.Row) { r.Repo = "web" }),
			state: status.StateWorking,
		},
		{
			name:  "another directory",
			body:  waitingBody,
			rows:  entry(func(r *plan.Row) { r.Dir = "app" }),
			state: status.StateWorking,
		},
		{
			name:  "the same command",
			body:  waitingBody,
			rows:  entry(func(*plan.Row) {}),
			state: status.StateWaitingForAcks,
		},
		{
			name:  "no ack declared",
			body:  frontPrefix + section("One", "gates: [make check, make lint]", "x", "-"),
			rows:  rows,
			state: status.StateWorking,
		},
		{
			name:  "no command",
			body:  frontPrefix + section("One", "acks: [a]", "x"),
			rows:  []plan.Row{checked(id, 3)},
			state: status.StateWaitingForAcks,
		},
		{
			name:  "a block that cannot be read",
			body:  frontPrefix + section("One", "gates: [make check, make lint]\nacks: [a, b]\nx: 1", "x", "-"),
			rows:  rows,
			state: status.StateWorking,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if step := stepOf(t, with(t, test.body, test.rows...), "One"); step.State != test.state {
				t.Errorf("%v, want %v", step.State, test.state)
			}
		})
	}
}

func TestOpenAndWorking(t *testing.T) {
	t.Parallel()

	body := func(marks ...string) string { return frontPrefix + section("One", "", marks...) }
	id := idsOf(t, body(" "))["One"]
	tests := []struct {
		name  string
		body  string
		rows  []plan.Row
		state status.State
	}{
		{
			name:  "open todos",
			body:  body(" ", " "),
			state: status.StateOpen,
		},
		{
			name:  "skipped by hand",
			body:  body("-", " "),
			state: status.StateOpen,
		},
		{
			name:  "in progress",
			body:  body(" ", "/"),
			state: status.StateWorking,
		},
		{
			name:  "done",
			body:  body(" ", "x"),
			state: status.StateWorking,
		},
		{
			name:  "a row",
			body:  body(" "),
			rows:  []plan.Row{unblock(id, 1)},
			state: status.StateWorking,
		},
		{
			name:  "another step's row",
			body:  body(" "),
			rows:  []plan.Row{unblock("s-000000", 1)},
			state: status.StateOpen,
		},
		{
			name:  "a closed step with open todos",
			body:  body(" "),
			rows:  []plan.Row{closeRow(id, 1, nil)},
			state: status.StateClosed,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if step := stepOf(t, with(t, test.body, test.rows...), "One"); step.State != test.state {
				t.Errorf("%v, want %v", step.State, test.state)
			}
		})
	}
}

func TestTheStatesAsJSONWritesThem(t *testing.T) {
	t.Parallel()

	for state, want := range map[status.State]string{
		status.StateOpen: "open", status.StateWorking: "working",
		status.StateWaitingForAcks: "waiting-for-acks", status.StateClosed: "closed",
	} {
		if state.String() != want {
			t.Errorf("%q, want %q", state.String(), want)
		}
	}
}

// The file's order is what happened, whatever the times say.
func TestRowsAreReadInTheOrderOfTheFile(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-1/3")

	body := frontPrefix + section("One", "", "x")
	id := idsOf(t, body)["One"]
	closed := closeRow(id, 50, nil)
	if step := stepOf(t, with(t, body, closed, reopen(id, 10, "again")), "One"); step.State != status.StateWorking {
		t.Errorf("a reopen below the close with an earlier time: %v", step.State)
	}
	if step := stepOf(t, with(t, body, reopen(id, 60, "again"), closed), "One"); step.State != status.StateClosed {
		t.Errorf("a close below the reopen with an earlier time: %v", step.State)
	}
}

func TestABlockThatWasUnblocked(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-4/8")

	body := frontPrefix + section("One", "", "/")
	id := idsOf(t, body)["One"]
	if step := stepOf(t, with(t, body, blockRow(id, 1, "stuck")), "One"); step.Blocked == nil {
		t.Error("the block row alone does not block the step")
	}
	if step := stepOf(t, with(t, body, blockRow(id, 1, "stuck"), unblock(id, 2)), "One"); step.Blocked != nil {
		t.Errorf("blocked by %+v", step.Blocked)
	}
}

func TestMarkers(t *testing.T) {
	t.Parallel()

	body := frontPrefix + section("One", "", "x", " ", "/", "-")
	id := idsOf(t, body)["One"]
	closing := closeRow(id, 5, nil)
	// A close that is not backed clears no marker.
	unbacked := closeRow(id, 5, []plan.Relied{pass(id, 4, "x")})
	tests := []struct {
		name      string
		rows      []plan.Row
		blocked   string
		reopened  string
		openTodos int
	}{
		{
			name: "none",
		},
		{
			name:    "two blocks",
			rows:    []plan.Row{blockRow(id, 1, "first"), blockRow(id, 2, "second")},
			blocked: "second",
		},
		{
			name:    "a block after an unblock",
			rows:    []plan.Row{unblock(id, 1), blockRow(id, 2, "again")},
			blocked: "again",
		},
		{
			name:      "a block that closed",
			rows:      []plan.Row{blockRow(id, 1, "stuck"), closing},
			openTodos: 2,
		},
		{
			name:    "a block that closed without backing",
			rows:    []plan.Row{blockRow(id, 1, "stuck"), unbacked},
			blocked: "stuck",
		},
		{
			name:     "a block, then a reopen",
			rows:     []plan.Row{blockRow(id, 1, "stuck"), reopen(id, 2, "later")},
			blocked:  "stuck",
			reopened: "later",
		},
		{
			name:     "a reopen, then a close that is not backed",
			rows:     []plan.Row{reopen(id, 1, "first"), unbacked},
			reopened: "first",
		},
		{
			name: "a block, a backed close and one that is not",
			rows: []plan.Row{blockRow(id, 1, "stuck"), closing, unbacked},
		},
		{
			name: "another step's block",
			rows: []plan.Row{blockRow("s-000000", 1, "stuck")},
		},
		{
			name:     "two reopens",
			rows:     []plan.Row{reopen(id, 1, "first"), reopen(id, 2, "second")},
			reopened: "second",
		},
		{
			name:      "closed since",
			rows:      []plan.Row{reopen(id, 1, "first"), closing},
			openTodos: 2,
		},
		{
			name:     "reopened since",
			rows:     []plan.Row{closing, reopen(id, 6, "later")},
			reopened: "later",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			step := stepOf(t, with(t, body, test.rows...), "One")
			var blocked, reopened string
			if step.Blocked != nil {
				blocked = step.Blocked.Reason
			}
			if step.Reopened != nil {
				reopened = step.Reopened.Reason
			}
			if blocked != test.blocked || reopened != test.reopened || len(step.OpenTodos) != test.openTodos {
				t.Errorf("blocked %q, reopened %q, open todos %+v", blocked, reopened, step.OpenTodos)
			}
		})
	}
}

func TestAStepStartedAhead(t *testing.T) {
	t.Parallel()

	body := frontPrefix + section("One", "", "x") + section("Two", "", "/") + section("Three", "", "/")
	id := idsOf(t, body)
	closeOne := closeRow(id["One"], 2, nil)
	row := func(steps, plans []string) plan.Row { return ahead(id["Three"], 1, steps, plans) }
	one := []string{id["One"]}
	tests := []struct {
		name string
		rows []plan.Row
		met  []string
		// ahead are the indexes of the rows that still apply.
		ahead []int
	}{
		{
			name:  "an open step",
			rows:  []plan.Row{row(one, nil)},
			ahead: []int{0},
		},
		{
			name: "a step closed since",
			rows: []plan.Row{row(one, nil), closeOne},
		},
		{
			name:  "one of two steps",
			rows:  []plan.Row{row([]string{id["One"], id["Two"]}, nil), closeOne},
			ahead: []int{0},
		},
		{
			name:  "a step that is gone",
			rows:  []plan.Row{row([]string{"s-000000"}, nil)},
			ahead: []int{0},
		},
		{
			name:  "a plan not ready to land",
			rows:  []plan.Row{row(nil, []string{"p-00000001"})},
			ahead: []int{0},
		},
		{
			name: "a plan that is met",
			rows: []plan.Row{row(nil, []string{"p-00000001"})},
			met:  []string{"p-00000001"},
		},
		{
			name:  "one of two plans",
			rows:  []plan.Row{row(nil, []string{"p-00000001", "p-00000002"})},
			met:   []string{"p-00000001"},
			ahead: []int{0},
		},
		{
			name:  "two rows",
			rows:  []plan.Row{row(one, nil), row([]string{id["Two"]}, nil), row([]string{id["Two"]}, nil), closeOne},
			ahead: []int{1, 2},
		},
		{
			name: "another step's row",
			rows: []plan.Row{ahead(id["Two"], 1, one, nil)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := with(t, body, test.rows...)
			var want []int
			for _, i := range test.ahead {
				want = append(want, p.Rows[i].Line)
			}
			if got := lines(report(t, p, test.met...).Steps[2].Ahead); !slices.Equal(got, want) {
				t.Errorf("rows %v, want %v", got, want)
			}
		})
	}
}

func TestRowsThatNameNoStepAreGroupedAsDetached(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-5/1")

	body := frontPrefix + section("One", "", "x")
	first, last := unblock("s-111111", 1), unblock("s-111111", 2)
	first.Title, last.Title = "An old title", "A later title"
	r := report(t, with(t, body, first, last))
	if len(r.Detached) != 1 || r.Detached[0].Step != "s-111111" || r.Detached[0].Title != "A later title" || len(r.Detached[0].Rows) != 2 {
		t.Errorf("detached %+v", r.Detached)
	}
}

func TestDetachedRowsAndSkips(t *testing.T) {
	t.Parallel()

	body := frontPrefix + section("One", "", "-") + section("Two", "", "x", "-")
	p, id := parse(t, body)
	todos := p.Steps()[1].Todos
	park := plan.Row{At: stamp(1), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}
	p = with(
		t,
		body,
		unblock("s-222222", 1),
		park,
		skip("s-111111", 2, "t-000000"),
		unblock("s-222222", 3),
		skip(id["One"], 4, "t-000001"),
		// The todo of another step is not gone.
		skip(id["One"], 5, todos[0].ID),
		skip(id["Two"], 5, todos[1].ID),
		skip(id["One"], 6, "t-000002"),
		// Only a skip row is a skip.
		unblock(id["One"], 8),
		ahead(id["One"], 9, nil, nil),
	)
	r := report(t, p)
	type group struct {
		step string
		rows []int
	}
	var got []group
	for _, d := range r.Detached {
		got = append(got, group{step: d.Step, rows: lines(d.Rows)})
	}
	at := func(i ...int) (out []int) {
		for _, i := range i {
			out = append(out, p.Rows[i].Line)
		}
		return out
	}
	want := []group{{
		step: "s-222222",
		rows: at(0, 3),
	}, {
		step: "s-111111",
		rows: at(2),
	}}
	if !reflect.DeepEqual(got, want) || !slices.Equal(lines(r.DetachedSkips), at(4, 7)) {
		t.Errorf("groups %+v, want %+v; skips %v", got, want, lines(r.DetachedSkips))
	}
}

// The close of a retitled step stays with the old ID.
func TestARetitledStepKeepsNoClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-5/1")

	body := frontPrefix + section("The old title", "", "x")
	id := idsOf(t, body)["The old title"]
	closing := closeRow(id, 1, nil)
	closing.Title = "Step 1: The old title"
	if step := stepOf(t, with(t, body, closing), "The old title"); step.State != status.StateClosed {
		t.Fatalf("before the retitle: %v", step.State)
	}
	r := report(t, with(t, frontPrefix+section("The new title", "", "x"), closing))
	if len(r.Detached) != 1 || r.Detached[0].Title != "Step 1: The old title" ||
		len(r.Detached[0].Rows) != 1 || r.Detached[0].Rows[0].Event != plan.EventClose ||
		r.Steps[0].State != status.StateWorking {
		t.Errorf("%+v", r)
	}
}

// A block that cannot be read leaves the gate and the acks unknown. It does not
// move a closed step, whose close is checked against what it says.
func TestAStepWhoseBlockCannotBeRead(t *testing.T) {
	t.Parallel()

	body := frontPrefix + section("One", "gate: [x]", "x")
	id := idsOf(t, body)["One"]
	step := stepOf(t, with(t, body, closeRow(id, 1, nil)), "One")
	commands, gateErr := step.Gate()
	acks, ackErr := step.Acks()
	var unreadable *status.Unreadable
	if step.State != status.StateClosed || commands != nil || acks != nil ||
		!errors.As(gateErr, &unreadable) || !errors.As(ackErr, &unreadable) {
		t.Errorf("%v, gate %+v %v, acks %+v %v", step.State, commands, gateErr, acks, ackErr)
	}

	step = stepOf(t, with(t, frontPrefix+section("One", "gates: [make]", "x")), "One")
	if commands, err := step.Gate(); err != nil || len(commands) != 1 || commands[0].Run != "make" {
		t.Errorf("gate %+v, %v", commands, err)
	}
}

// A row that cannot be read may be the reopen of a close, so a plan with an
// error has no status.
func TestAPlanWithAnErrorHasNoStatus(t *testing.T) {
	t.Parallel()

	body := frontPrefix + section("One", "", "x")
	id := idsOf(t, body)["One"]
	line, err := closeRow(id, 1, nil).Encode()
	if err != nil {
		t.Fatal(err)
	}
	recordSuffix := "## Record\n\n```ratchet-record\n" + line + "\n{\"event\":\"reopened\"}\n```\n"
	for name, content := range map[string]string{
		"a bad row":       body + recordSuffix,
		"a conflict":      frontPrefix + "<<<<<<< ours\n" + section("One", "", "x"),
		"bad front":       "---\nratchet: 1\nplan: nope\n---\n" + section("One", "", "x"),
		"a newer version": "---\nratchet: 2\nplan: p-1234abcd\n---\n" + section("One", "", "x"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := status.Steps(plan.Parse([]byte(content)), nil)
			var unreadable *status.Unreadable
			if r != nil || !errors.As(err, &unreadable) || len(unreadable.Problems) == 0 {
				t.Errorf("%+v, %v", r, err)
			}
		})
	}
}

// A checked row counts until a reopen or a failure follows it, whether or not
// it is backed.
func TestWhetherTheLatestCheckedRowCounts(t *testing.T) {
	t.Parallel()

	body := frontPrefix + section("One", "", "x")
	_, ids := parse(t, body)
	id := ids["One"]
	unbacked := checked(id, 3, pass(id, 1, "make check"))
	for _, c := range []struct {
		name string
		rows []plan.Row
		want bool
	}{
		{
			name: "no row",
			rows: nil,
			want: false,
		},
		{
			name: "a checked row",
			rows: []plan.Row{checked(id, 3)},
			want: true,
		},
		{
			name: "an unbacked one",
			rows: []plan.Row{unbacked},
			want: true,
		},
		{
			name: "then a failure",
			rows: []plan.Row{checked(id, 3), failed(id, 4)},
			want: false,
		},
		{
			name: "then a reopen",
			rows: []plan.Row{checked(id, 3), reopen(id, 4, "why")},
			want: false,
		},
		{
			name: "a reopen first",
			rows: []plan.Row{reopen(id, 2, "why"), checked(id, 3)},
			want: true,
		},
		{
			name: "of another step",
			rows: []plan.Row{checked("s-000000", 3)},
			want: false,
		},
	} {
		if got := stepOf(t, with(t, body, c.rows...), "One").CheckedCounts; got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// A failure after the pass that a close relies on voids the ack given before
// it, so only a close that names an ack given since stays backed.
func TestAFailureBetweenAPassAndItsCloseWithAnAck(t *testing.T) {
	t.Parallel()

	id := idsOf(t, waitingBody)["One"]
	closing := closeRow(id, 9, []plan.Relied{pass(id, 2, "make check")}, "a")
	for _, c := range []struct {
		name string
		rows []plan.Row
		want status.State
	}{
		{
			name: "ack, then failure",
			rows: []plan.Row{gate(id, 2, "make check"), ack(id, 3, "a"), failed(id, 4), closing},
			want: status.StateWorking,
		},
		{
			name: "failure, then ack",
			rows: []plan.Row{gate(id, 2, "make check"), failed(id, 3), ack(id, 4, "a"), closing},
			want: status.StateClosed,
		},
	} {
		if got := stepOf(t, with(t, waitingBody, c.rows...), "One").State; got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
