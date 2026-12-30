package status_test

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// generator appends rows to a plan. It knows of each close whether it wrote it
// to be backed, so what a test expects of the close does not come from the code
// under test.
type generator struct {
	*rand.Rand
	// passes are the gate passes so far, by step.
	passes map[string][]plan.Relied
	steps  []string
	// acked holds the steps whose ack a counts: given since the step's last
	// reopen and last failed gate.
	acked map[string]struct{}
	// withAck and borrowed count the closes written to be backed that need the
	// ack or a pass of another step.
	withAck  int
	borrowed int
	now      status.Hashes
	at       int
}

// randomPlan is a plan of one to four steps with gates, acks, after-landing
// steps and todos in every state.
func (g *generator) randomPlan() string {
	body := frontPrefix
	landing := false
	for _, title := range []string{"One", "Two", "Three", "Four"}[:1+g.IntN(4)] {
		var block []string
		if g.IntN(2) == 0 {
			block = append(block, []string{"gates: [make check]", "gates: [make check, make lint]"}[g.IntN(2)])
		}
		if g.IntN(3) == 0 {
			block = append(block, "acks: [{name: a, claim: it works}]")
		}
		if landing = landing || g.IntN(6) == 0; landing {
			block = append(block, after)
		}
		marks := make([]string, 1+g.IntN(3))
		for i := range marks {
			marks[i] = []string{" ", "/", "x", "-"}[g.IntN(4)]
		}
		body += section(title, strings.Join(block, "\n"), marks...)
	}
	return body
}

type expectation int

const (
	expectationAnyRow expectation = iota
	expectationBackedClose
	expectationUnbackedClose
)

// randomRow returns a row that Ratchet could append for one of the steps.
func (g *generator) randomRow(step string) (plan.Row, expectation) {
	g.at++
	at := g.at
	// some returns a random choice of the step's passes.
	some := func() []plan.Relied {
		var out []plan.Relied
		for _, p := range g.passes[step] {
			if g.IntN(2) == 0 {
				out = append(out, p)
			}
		}
		return out
	}
	// The rows that change whether a step is closed come more often than the
	// rest, so that a run of few rows still meets each of them.
	switch g.IntN(28) {
	case 0, 1, 2:
		run := []string{"make check", "make lint"}[g.IntN(2)]
		g.passes[step] = append(g.passes[step], pass(step, at, run))
		return gate(step, at, run), expectationAnyRow
	case 3:
		delete(g.acked, step)
		return failed(step, at), expectationAnyRow
	case 4, 24, 25, 26, 27:
		g.acked[step] = struct{}{}
		return ack(step, at, "a"), expectationAnyRow
	case 5:
		return checked(step, at, some()...), expectationAnyRow
	case 6, 7, 18, 19:
		relied := some()
		var others []plan.Relied
		for _, other := range g.steps {
			if other != step {
				others = append(others, g.passes[other]...)
			}
		}
		if len(others) > 0 && g.IntN(2) == 0 {
			g.borrowed++
			relied = append(relied, others[g.IntN(len(others))])
		}
		if _, acked := g.acked[step]; acked {
			g.withAck++
			return closeRow(step, at, relied, "a"), expectationBackedClose
		}
		return closeRow(step, at, relied), expectationBackedClose
	case 8, 20, 21:
		// A pass that no gate row records, or an ack that was never given.
		if g.IntN(2) == 0 {
			return closeRow(step, at, append(some(), pass(step, at, "make check"))), expectationUnbackedClose
		}
		// Ack a was never given, or a reopen or a failure voided it.
		if _, acked := g.acked[step]; !acked {
			return closeRow(step, at, some(), "a"), expectationUnbackedClose
		}
		return closeRow(step, at, some(), "nobody"), expectationUnbackedClose
	case 9, 22, 23:
		delete(g.acked, step)
		return reopen(step, at, "why"), expectationAnyRow
	case 10:
		return blockRow(step, at, "why"), expectationAnyRow
	case 11:
		return unblock(step, at), expectationAnyRow
	case 12:
		return skip(step, at, "t-000000"), expectationAnyRow
	case 13:
		return ahead(step, at, []string{"s-000000"}, []string{idB}), expectationAnyRow
	case 14:
		r := row(plan.EventStart, plan.RoleRatchet, step, at)
		r.Trees = trees("api", "t2")
		return r, expectationAnyRow
	case 15:
		return plan.Row{At: stamp(at), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}, expectationAnyRow
	case 16:
		return plan.Row{At: stamp(at), Event: plan.EventUnpark, By: plan.RoleUser}, expectationAnyRow
	}
	// An unready row is left out, since it is how a plan stops being ready, and
	// a ready row has the hashes of the plan as it is.
	return readyRow(g.now.Contract, g.now.Text), expectationAnyRow
}

func TestRowsNeverCloseAStepUnprovedOrUnreadyAPlan(t *testing.T) {
	t.Parallel()
	testutil.Slow(t)

	const seed = 1
	g := &generator{Rand: rand.New(rand.NewPCG(seed, 0))}
	// The run has to reach each of these for the facts to mean anything.
	var closed, reopenedFromClosed, unbackedOnClosed, unbackedOnOpen int
	for n := range 40 {
		content := g.randomPlan()
		g.passes, g.now, g.at = map[string][]plan.Relied{}, hashes(t, content), 0
		g.acked = map[string]struct{}{}
		content = appendRows(t, content, readyRow(g.now.Contract, g.now.Text))
		before := set(content)[0]
		g.steps = nil
		for _, s := range before.Report.Steps {
			g.steps = append(g.steps, s.ID)
		}
		for range 30 {
			step := g.steps[g.IntN(len(g.steps))]
			// Some rows are for a step that is gone.
			if g.IntN(10) == 0 {
				step = "s-000000"
			}
			r, expected := g.randomRow(step)
			content = appendRows(t, content, r)
			got := set(content)[0]
			if got.Err != nil {
				t.Fatalf("seed %d, plan %d: %v\n%s", seed, n, got.Err, content)
			}
			fail := func(what string) {
				t.Fatalf("seed %d, plan %d: %s after the last row of\n%s", seed, n, what, content)
			}
			if got.Approval != status.ApprovalReady {
				fail("the plan is " + got.Approval.String())
			}
			for i, s := range got.Report.Steps {
				was, is := before.Report.Steps[i].State == status.StateClosed, s.State == status.StateClosed
				own := r.Step == s.ID
				allowed := own && (r.Event == plan.EventReopen || expected == expectationUnbackedClose)
				if was && !is && !allowed {
					fail("a " + string(r.Event) + " row unclosed " + s.Title)
				}
				switch {
				case own && expected == expectationUnbackedClose:
					if is {
						fail("an unbacked close left " + s.Title + " closed")
					}
					if was {
						unbackedOnClosed++
					} else {
						unbackedOnOpen++
					}
				case own && expected == expectationBackedClose:
					if !is {
						fail("a backed close left " + s.Title + " not closed")
					}
					closed++
				case !was && is:
					fail("a " + string(r.Event) + " row closed " + s.Title)
				case was && !is:
					reopenedFromClosed++
				}
			}
			before = got
		}
	}
	for what, n := range map[string]int{
		"backed closes": closed, "reopens of a closed step": reopenedFromClosed,
		"unbacked closes of a closed step": unbackedOnClosed, "unbacked closes of an open one": unbackedOnOpen,
		"closes with an ack": g.withAck, "closes on another step's pass": g.borrowed,
	} {
		if n < 30 {
			t.Errorf("seed %d: only %d %s", seed, n, what)
		}
	}
}
