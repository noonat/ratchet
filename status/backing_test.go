package status_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// backingBody has a step with a command and two acks.
var backingBody = frontPrefix + section("One", "gates: [make check]\nacks: [a, b]", "x")

// noRow is what a close lacks when no gate row matches a relied entry.
func noRow(step, run string) string {
	return fmt.Sprintf("no gate row above it records %q in api, directory . for step %s at the time it gives", run, step)
}

// Each case is the record of a step with one close row in it.
func TestACloseIsBackedByTheRowsAboveIt(t *testing.T) {
	t.Parallel()

	id := idsOf(t, backingBody)["One"]
	relied := []plan.Relied{pass(id, 1, "make check")}
	good := gate(id, 1, "make check")
	closing := closeRow(id, 5, relied)
	with2 := func(f func(*plan.Row)) []plan.Row {
		r := gate(id, 1, "make check")
		f(&r)
		return []plan.Row{r, closing}
	}
	closed := func(f func(*plan.Row), rows ...plan.Row) []plan.Row {
		c := closeRow(id, 5, relied)
		f(&c)
		return append(rows, c)
	}
	treesAre := func(of map[string]*string) func(*plan.Row) {
		return func(c *plan.Row) { c.Trees = of }
	}
	both := func(of map[string]*string) plan.Row {
		r := good
		r.Before, r.After = of, of
		return r
	}
	otherTrees := func(line string) string {
		return `the gate row at line ` + line + ` passed "make check" in api, directory . on other files of api than "trees" gives`
	}
	// The first row of backingBody's record is on line 18.
	const first = "18"
	failure := []string{`the gate row at line ` + first + ` records a failure of "make check" in api, directory .`}
	missingRow := []string{noRow(id, "make check")}

	tests := []struct {
		name string
		rows []plan.Row
		// missing is nil for a close that is backed.
		missing []string
	}{
		{
			name: "a pass",
			rows: []plan.Row{good, closing},
		},
		{
			name: "nothing relied on",
			rows: []plan.Row{closeRow(id, 5, nil)},
		},
		{
			name:    "no gate row",
			rows:    []plan.Row{closing},
			missing: missingRow,
		},
		{
			name:    "a pass below the close",
			rows:    []plan.Row{closing, good},
			missing: missingRow,
		},
		{
			name:    "another step",
			rows:    with2(func(r *plan.Row) { r.Step = "s-000000" }),
			missing: missingRow,
		},
		{
			name:    "another command",
			rows:    with2(func(r *plan.Row) { r.Run = "make" }),
			missing: missingRow,
		},
		{
			name:    "another repository",
			rows:    with2(func(r *plan.Row) { r.Repo = "web" }),
			missing: missingRow,
		},
		{
			name:    "another directory",
			rows:    with2(func(r *plan.Row) { r.Dir = "app" }),
			missing: missingRow,
		},
		{
			name:    "another time",
			rows:    with2(func(r *plan.Row) { r.At = stamp(2) }),
			missing: missingRow,
		},
		{
			name:    "a failure",
			rows:    []plan.Row{failed(id, 1), closing},
			missing: failure,
		},
		{
			name:    "changed while it ran",
			rows:    with2(func(r *plan.Row) { r.Before = trees("api", "t0") }),
			missing: failure,
		},
		{
			name: "a failure, then a pass in the same second",
			rows: []plan.Row{failed(id, 1), good, closing},
		},
		{
			name: "a pass, then a failure in the same second",
			rows: []plan.Row{good, failed(id, 1), closing},
		},
		{
			name:    "a pass on other files",
			rows:    []plan.Row{both(trees("api", "t2")), closing},
			missing: []string{otherTrees(first)},
		},
		{
			name: "null on both sides",
			rows: closed(treesAre(trees("api", "null")), both(trees("api", "null"))),
		},
		{
			name:    "a null pass, other trees",
			rows:    []plan.Row{both(trees("api", "null")), closing},
			missing: []string{otherTrees(first)},
		},
		{
			name:    "a pass, null trees",
			rows:    closed(treesAre(trees("api", "null")), good),
			missing: []string{otherTrees(first)},
		},
		{
			name:    "trees of more than the pass ran over",
			rows:    closed(treesAre(trees("api", "t1", "web", "null")), good),
			missing: []string{`the gate row at line 18 passed "make check" in api, directory . on other files of web than "trees" gives`},
		},
		{
			name: "a pass over more than the trees",
			rows: []plan.Row{both(trees("api", "t1", "web", "w1")), closing},
		},
		{
			name:    "no trees",
			rows:    closed(treesAre(nil), good),
			missing: []string{`"trees" has no fingerprint of api for "make check" in api, directory .`},
		},
		{
			name:    "trees without the command's repository",
			rows:    closed(treesAre(trees("web", "w1")), both(trees("api", "t1", "web", "w1"))),
			missing: []string{`"trees" has no fingerprint of api for "make check" in api, directory .`},
		},
		{
			name:    "one of two passes",
			rows:    []plan.Row{good, closeRow(id, 5, []plan.Relied{pass(id, 1, "make check"), pass(id, 2, "make lint")})},
			missing: []string{noRow(id, "make lint")},
		},
		{
			name: "acks",
			rows: []plan.Row{good, ack(id, 2, "a"), ack(id, 3, "b"), closeRow(id, 5, relied, "a", "b")},
		},
		{
			name:    "a missing ack",
			rows:    []plan.Row{good, ack(id, 3, "b"), closeRow(id, 5, relied, "a", "b")},
			missing: []string{`no ack row for "a" that counts is above it`},
		},
		{
			name:    "an ack below the close",
			rows:    []plan.Row{good, closeRow(id, 5, relied, "a"), ack(id, 6, "a")},
			missing: []string{`no ack row for "a" that counts is above it`},
		},
		{
			name:    "an ack of another step",
			rows:    []plan.Row{good, ack("s-000000", 2, "a"), closeRow(id, 5, relied, "a")},
			missing: []string{`no ack row for "a" that counts is above it`},
		},
		{
			name:    "an ack before a failure",
			rows:    []plan.Row{ack(id, 2, "a"), failed(id, 3), good, closeRow(id, 5, relied, "a")},
			missing: []string{`no ack row for "a" that counts is above it`},
		},
		{
			name:    "an ack before a reopen",
			rows:    []plan.Row{ack(id, 2, "a"), reopen(id, 3, "again"), good, closeRow(id, 5, relied, "a")},
			missing: []string{`no ack row for "a" that counts is above it`},
		},
		// GATE-7 keeps Ratchet from relying on such a pass. A failure from
		// another checkout can be recorded between a close's gate and its row.
		{
			name: "a failure between the pass and the close",
			rows: []plan.Row{good, failed(id, 2), closing},
		},
		{
			name: "a failure below the close",
			rows: []plan.Row{good, ack(id, 2, "a"), closeRow(id, 5, relied, "a"), failed(id, 6)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := with(t, backingBody, test.rows...)
			step := stepOf(t, p, "One")
			var missing []string
			if len(step.Unbacked) > 0 {
				missing = step.Unbacked[0].Missing
			}
			want := status.StateClosed
			if test.missing != nil {
				want = status.StateWorking
			}
			if step.State != want || !slices.Equal(missing, test.missing) {
				t.Errorf("%v, missing %q\nwant %v, %q", step.State, missing, want, test.missing)
			}
		})
	}
}

func TestACloseWithNoGateRowIsNotBacked(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-14/1")

	id := idsOf(t, backingBody)["One"]
	p := with(t, backingBody, closeRow(id, 5, []plan.Relied{pass(id, 1, "make check")}))
	step := stepOf(t, p, "One")
	want := []string{"row 0: " + noRow(id, "make check")}
	if step.State != status.StateWorking || !slices.Equal(unbackedParts(p, step), want) {
		t.Errorf("%v, %q", step.State, unbackedParts(p, step))
	}
}

// A close is checked against what it says it relied on (STA-14), so one that
// says nothing is backed, whatever the step declares.
func TestACloseThatReliesOnNothingClosesAStepWithAGateAndAcks(t *testing.T) {
	t.Parallel()

	id := idsOf(t, backingBody)["One"]
	forged := closeRow(id, 1, []plan.Relied{})
	forged.Trees, forged.Acks = trees(), []string{}
	step := stepOf(t, with(t, backingBody, forged), "One")
	if step.State != status.StateClosed || step.Unbacked != nil {
		t.Errorf("%v, %+v", step.State, step.Unbacked)
	}
}

func TestACloseThatNamesAFailureIsNotBacked(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-14/2")

	id := idsOf(t, backingBody)["One"]
	p := with(t, backingBody, failed(id, 1), closeRow(id, 5, []plan.Relied{pass(id, 1, "make check")}))
	step := stepOf(t, p, "One")
	if step.State != status.StateWorking || len(step.Unbacked) != 1 {
		t.Errorf("%v, %+v", step.State, step.Unbacked)
	}
}

// Step Two's close reused the pass of step One, which is then retitled.
func TestAReusedPassBacksTheCloseAfterItsStepIsRetitled(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-14/3")

	matterPrefix := "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\ngates: [make check]\n---\n"
	body := matterPrefix + section("One", "", "x") + section("Two", "", "x")
	id := idsOf(t, body)
	reused := pass(id["One"], 1, "make check")
	reused.Reused = true
	rows := []plan.Row{
		gate(id["One"], 1, "make check"),
		closeRow(id["One"], 2, []plan.Relied{pass(id["One"], 1, "make check")}),
		closeRow(id["Two"], 3, []plan.Relied{reused}),
	}
	retitled := matterPrefix + section("First", "", "x") + section("Two", "", "x")
	for _, content := range []string{body, retitled} {
		step := stepOf(t, with(t, content, rows...), "Two")
		if step.State != status.StateClosed || step.Unbacked != nil {
			t.Errorf("%v, %+v", step.State, step.Unbacked)
		}
	}
	if first := stepOf(t, with(t, retitled, rows...), "First"); first.State != status.StateWorking {
		t.Errorf("the retitled step is %v", first.State)
	}
}

// The latest close decides whether the step is closed, and a backed close
// makes the earlier rows that are not moot.
func TestWhichRowsAreReportedAsNotBacked(t *testing.T) {
	t.Parallel()

	id := idsOf(t, backingBody)["One"]
	good := gate(id, 1, "make check")
	backed := closeRow(id, 2, []plan.Relied{pass(id, 1, "make check")})
	// Each names a pass of its own, so that its message says which it is.
	bad := func(n int) plan.Row { return closeRow(id, n, []plan.Relied{pass(id, n, "make check")}) }
	badChecked := func(n int) plan.Row { return checked(id, n, pass(id, n, "make check")) }
	goodChecked := checked(id, 3, pass(id, 1, "make check"))

	tests := []struct {
		name  string
		rows  []plan.Row
		state status.State
		// unbacked are the indexes of the rows that are reported.
		unbacked []int
	}{
		{
			name:  "not backed, then backed",
			rows:  []plan.Row{bad(10), badChecked(11), good, backed},
			state: status.StateClosed,
		},
		{
			name:     "backed, then not",
			rows:     []plan.Row{good, backed, bad(10)},
			state:    status.StateWorking,
			unbacked: []int{2},
		},
		{
			name:     "two that are not",
			rows:     []plan.Row{bad(10), bad(11)},
			state:    status.StateWorking,
			unbacked: []int{0, 1},
		},
		{
			name:     "a checked row that is not",
			rows:     []plan.Row{badChecked(10)},
			state:    status.StateWorking,
			unbacked: []int{0},
		},
		{
			name:     "a checked row after a backed close",
			rows:     []plan.Row{good, backed, badChecked(10)},
			state:    status.StateClosed,
			unbacked: []int{2},
		},
		{
			name:     "a backed checked row does not make one moot",
			rows:     []plan.Row{badChecked(10), good, goodChecked},
			state:    status.StateWaitingForAcks,
			unbacked: []int{0},
		},
		{
			name:     "the latest checked row is not backed",
			rows:     []plan.Row{good, goodChecked, badChecked(10)},
			state:    status.StateWorking,
			unbacked: []int{2},
		},
		{
			name:     "a close that is not, after a checked row that is",
			rows:     []plan.Row{good, goodChecked, bad(10)},
			state:    status.StateWaitingForAcks,
			unbacked: []int{2},
		},
		{
			name:  "another step's",
			rows:  []plan.Row{closeRow("s-000000", 9, []plan.Relied{pass("s-000000", 9, "x")})},
			state: status.StateWorking,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := with(t, backingBody, test.rows...)
			step := stepOf(t, p, "One")
			var got []int
			for _, u := range step.Unbacked {
				got = append(got, slices.IndexFunc(p.Rows, func(r plan.Row) bool { return r.Line == u.Row.Line }))
			}
			if step.State != test.state || !slices.Equal(got, test.unbacked) {
				t.Errorf("%v, not backed %v, want %v, %v", step.State, got, test.state, test.unbacked)
			}
		})
	}
}
