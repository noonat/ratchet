package status_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// Each case of this test starts from a pass that is reused and changes one
// thing, so that the condition of GATE-7 that the change breaks is the only one
// that can refuse it.
func TestAPassHoldsOnlyUnderEveryCondition(t *testing.T) {
	t.Parallel()

	command := status.Command{Run: "make check", Repo: "app", Dir: "."}
	tree := func(s string) *string { return &s }
	now := func() map[string]*string { return map[string]*string{"app": tree("a1"), "web": tree("w1")} }
	pass := func(change ...func(*plan.Row)) plan.Row {
		zero := 0
		row := plan.Row{
			At: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), Event: plan.EventGate, By: plan.RoleRatchet,
			Step: "s-111111", Run: command.Run, Repo: command.Repo, Dir: command.Dir, Exit: &zero,
			Before: now(), After: now(),
		}
		for _, c := range change {
			c(&row)
		}
		return row
	}
	exit := func(n int) func(*plan.Row) { return func(r *plan.Row) { r.Exit = &n } }
	// ran sets the second in which the run ended, counted from that of pass, and
	// how long it took.
	ran := func(second int, ms int64) func(*plan.Row) {
		return func(r *plan.Row) { r.At, r.Millis = r.At.Add(time.Duration(second)*time.Second), ms }
	}
	// long has the largest duration that a row can give, which overflows a
	// time.Duration.
	long := func(r *plan.Row) { r.Millis = math.MaxInt64 }
	ancient := func(r *plan.Row) { r.At = time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC) }
	timedOut := func(r *plan.Row) { r.Exit, r.Ended = nil, plan.EndedTimedOut }
	both := func(repo string, value *string) func(*plan.Row) {
		return func(r *plan.Row) { r.Before[repo], r.After[repo] = value, value }
	}

	tests := []struct {
		name  string
		rows  []plan.Row
		trees map[string]*string
		// want is the index of the row whose pass is reused, or -1.
		want int
	}{
		{
			name:  "the pass",
			rows:  []plan.Row{pass()},
			trees: now(),
			want:  0,
		},
		{
			name:  "no row",
			rows:  nil,
			trees: now(),
			want:  -1,
		},
		{
			name:  "another command",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Run = "make test" })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "the command with more space",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Run = "make  check" })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "another repository of the command",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Repo = "web" })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "another directory",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Dir = "sub" })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a failure",
			rows:  []plan.Row{pass(exit(1))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a timeout",
			rows:  []plan.Row{pass(timedOut)},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a close row and no gate row",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Event = plan.EventClose })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "files that changed during the run",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Before["app"] = tree("a0") })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "files that changed back during the run",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.After["app"] = tree("a0") })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "files that changed since",
			rows:  []plan.Row{pass(both("app", tree("a0")))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "another repository that changed since",
			rows:  []plan.Row{pass(both("web", tree("w0")))},
			trees: now(),
			want:  -1,
		},
		{
			name: "a repository missing from both maps",
			rows: []plan.Row{pass(func(r *plan.Row) {
				delete(r.Before, "web")
				delete(r.After, "web")
			})},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a repository missing from before",
			rows:  []plan.Row{pass(func(r *plan.Row) { delete(r.Before, "web") })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a repository missing from after",
			rows:  []plan.Row{pass(func(r *plan.Row) { delete(r.After, "web") })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a fingerprint that the row could not take",
			rows:  []plan.Row{pass(both("web", nil))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a fingerprint that cannot be taken now",
			rows:  []plan.Row{pass()},
			trees: map[string]*string{"app": tree("a1"), "web": nil},
			want:  -1,
		},
		// STA-2 counts two nulls as one value, and GATE-7 does not reuse them.
		{
			name:  "a fingerprint taken neither then nor now",
			rows:  []plan.Row{pass(both("web", nil))},
			trees: map[string]*string{"app": tree("a1"), "web": nil},
			want:  -1,
		},
		{
			name:  "no repository of the gate",
			rows:  []plan.Row{pass()},
			trees: map[string]*string{},
			want:  -1,
		},
		{
			name:  "a repository that the gate does not run in",
			rows:  []plan.Row{pass(both("lib", tree("l0")))},
			trees: now(),
			want:  0,
		},
		{
			name:  "a later failure on the same files",
			rows:  []plan.Row{pass(), pass(exit(1))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a later failure on other files",
			rows:  []plan.Row{pass(), pass(exit(1), both("app", tree("a0")))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a later failure of another step",
			rows:  []plan.Row{pass(), pass(exit(1), func(r *plan.Row) { r.Step = "s-222222" })},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a later timeout",
			rows:  []plan.Row{pass(), pass(timedOut)},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a later run during which files changed",
			rows:  []plan.Row{pass(), pass(func(r *plan.Row) { r.After["app"] = tree("a2") })},
			trees: now(),
			want:  -1,
		},
		{
			name: "a later change of a repository outside the gate",
			rows: []plan.Row{pass(), pass(func(r *plan.Row) {
				r.Before["lib"], r.After["lib"] = tree("l0"), tree("l1")
			})},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a later failure of another command",
			rows:  []plan.Row{pass(), pass(exit(1), func(r *plan.Row) { r.Run = "make test" })},
			trees: now(),
			want:  0,
		},
		{
			name:  "a pass after a failure",
			rows:  []plan.Row{pass(exit(1)), pass(ran(5, 1000))},
			trees: now(),
			want:  1,
		},
		{
			name:  "a pass of another step",
			rows:  []plan.Row{pass(func(r *plan.Row) { r.Step = "s-999999" })},
			trees: now(),
			want:  0,
		},
		{
			name:  "an older pass on these files",
			rows:  []plan.Row{pass(), pass(both("app", tree("a0")))},
			trees: now(),
			want:  0,
		},
		{
			name: "an older pass that has every repository",
			rows: []plan.Row{pass(), pass(func(r *plan.Row) {
				delete(r.Before, "web")
				delete(r.After, "web")
			})},
			trees: now(),
			want:  0,
		},
		{
			name:  "the latest of two passes",
			rows:  []plan.Row{pass(), pass()},
			trees: now(),
			want:  1,
		},
		// A row's time says nothing about its place (STA-1).
		{
			name: "a later failure with an earlier time",
			rows: []plan.Row{pass(), pass(exit(1), func(r *plan.Row) {
				r.At = r.At.Add(-time.Hour)
			})},
			trees: now(),
			want:  -1,
		},
		// The failure was recorded while the pass's run was under way, and the
		// pass's row was appended below it.
		{
			name:  "a failure that ended while the pass ran",
			rows:  []plan.Row{pass(exit(1), ran(5, 0)), pass(ran(10, 8000))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a failure that ended in the second the pass started",
			rows:  []plan.Row{pass(exit(1), ran(2, 0)), pass(ran(10, 8000))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a pass that started within that second",
			rows:  []plan.Row{pass(exit(1), ran(2, 0)), pass(ran(10, 7001))},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a pass that started in the next second",
			rows:  []plan.Row{pass(exit(1), ran(2, 0)), pass(ran(10, 7000))},
			trees: now(),
			want:  1,
		},
		{
			name:  "a failure that ended after the pass did",
			rows:  []plan.Row{pass(exit(1), ran(20, 0)), pass(ran(10, 0))},
			trees: now(),
			want:  -1,
		},
		{
			name: "a failure far above that ended last",
			rows: []plan.Row{
				pass(exit(1), ran(20, 0)), pass(exit(1)), pass(ran(10, 0)),
			},
			trees: now(),
			want:  -1,
		},
		{
			name: "a failure below another that ended later than it",
			rows: []plan.Row{
				pass(exit(1)), pass(exit(1), ran(20, 0)), pass(ran(10, 0)),
			},
			trees: now(),
			want:  -1,
		},
		{
			name: "a clean pass below one that overlapped",
			rows: []plan.Row{
				pass(exit(1), ran(5, 0)), pass(ran(10, 0)), pass(ran(11, 9000)),
			},
			trees: now(),
			want:  1,
		},
		{
			name:  "a pass with no duration in the failure's second",
			rows:  []plan.Row{pass(exit(1)), pass()},
			trees: now(),
			want:  -1,
		},
		{
			name:  "a duration too long for a time",
			rows:  []plan.Row{pass(exit(1)), pass(ran(10, 0), long)},
			trees: now(),
			want:  -1,
		},
		{
			name:  "the longest duration from the earliest time",
			rows:  []plan.Row{pass(exit(1), ancient), pass(ancient, long)},
			trees: now(),
			want:  -1,
		},
		{
			name:  "the longest duration with no failure",
			rows:  []plan.Row{pass(long)},
			trees: now(),
			want:  0,
		},
		{
			name: "a failure of another command that ended later",
			rows: []plan.Row{
				pass(exit(1), ran(20, 0), func(r *plan.Row) { r.Run = "make test" }), pass(),
			},
			trees: now(),
			want:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for i := range tt.rows {
				tt.rows[i].Line = i + 1
			}
			row, ok := status.Reusable(tt.rows, command, tt.trees)
			got := -1
			if ok {
				got = row.Line - 1
			}
			if got != tt.want {
				t.Errorf("reused row %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTheRepositoriesThatDiffer(t *testing.T) {
	t.Parallel()

	a, b := "1", "2"
	want := map[string]*string{"web": &a, "app": &a, "lib": nil, "doc": &a, "same": nil}
	got := map[string]*string{"web": &b, "app": nil, "lib": &a, "same": nil}
	if differing := status.Differing(got, want); !slices.Equal(differing, []string{"app", "doc", "lib", "web"}) {
		t.Errorf("differing %v", differing)
	}
}
