package engine_test

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// ack gives the acks on the step as a user would.
func (c *checkout) ack(step int, names ...string) *engine.CloseReport {
	c.t.Helper()
	return c.doneWith(c.t.Context(), engine.StepClose{
		Step: c.id(step),
		Acks: names,
		Caller: engine.Caller{
			By: plan.RoleUser,
		},
	})
}

// wantNoAck checks that the command was refused with the code and that the plan
// holds no ack and no close.
func (c *checkout) wantNoAck(report *engine.CloseReport, code api.Code) *api.Refusal {
	c.t.Helper()
	refusal := c.refusedAck(report, code)
	for _, event := range c.rowsOf() {
		if event == plan.EventAck || event == plan.EventClose {
			c.t.Errorf("the plan has a %s row:\n%s", event, c.read())
		}
	}
	return refusal
}

// refusedAck checks that the command was refused with the code.
func (c *checkout) refusedAck(report *engine.CloseReport, code api.Code) *api.Refusal {
	c.t.Helper()
	r := report.Document.Results[0]
	if r.OK || r.After != nil || r.Error == nil || r.Error.Code != code || len(report.Failures) != 1 {
		c.t.Errorf("result %+v, error %+v, failures %v, want %s", r, r.Error, report.Failures, code)
	}
	if r.Error == nil {
		return &api.Refusal{}
	}
	return r.Error
}

// acks returns the names of the plan's ack rows, in order.
func (c *checkout) acks() []string {
	c.t.Helper()
	var names []string
	for _, row := range plan.Parse([]byte(c.read())).Rows {
		if row.Event == plan.EventAck {
			names = append(names, row.Ack)
		}
	}
	return names
}

func (c *checkout) status(step int) string {
	c.t.Helper()
	return detail(c.t, c.engine, c.scope(), "plan").Steps[step].Status
}

// twoAcks makes the step that ships need a second ack, other-one.
func (c *checkout) twoAcks() {
	c.t.Helper()
	const first = "  - {name: tearout-matched, claim: the tearout matches}\n"
	c.edit(first, first+"  - {name: other-one, claim: the other one holds}\n")
}

// waiting returns a checkout whose step that ships was said to be done, and
// waits for its ack.
func waiting(t *testing.T) *checkout {
	t.Helper()
	c := newClose(t)
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	return c
}

func TestTheLastAckClosesOnTheRecordedPass(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-5/2")

	c := newClose(t)
	done := c.done(closeShip)
	c.wantClosed(done, "waiting-for-acks")
	// The result says that the gate passed, and which ack is missing.
	if r := done.Document.Results[0]; len(r.Close.Gates) != 1 || r.Close.Gates[0].Outcome != api.OutcomePassed ||
		!slices.Contains(r.Notes, "waiting for these acks from a user: tearout-matched") || len(c.ran) != 1 {
		t.Errorf("result %+v, ran %q", r, c.ran)
	}
	report := c.ack(closeShip, "tearout-matched")
	c.wantClosed(report, "closed")
	if len(c.ran) != 0 {
		t.Errorf("ran %q", c.ran)
	}
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventAck, plan.EventClose)
	rows := plan.Parse([]byte(c.read())).Rows
	ack, closed := rows[2], rows[3]
	if ack.By != plan.RoleUser || ack.Channel != plan.ChannelCLI || ack.Ack != "tearout-matched" || ack.Via != "" ||
		ack.Step != c.id(closeShip) || closed.By != plan.RoleRatchet ||
		!slices.Equal(closed.Acks, []string{"tearout-matched"}) || len(closed.Relied) != 1 || !closed.Relied[0].Reused {
		t.Errorf("ack %+v, close %+v", ack, closed)
	}
	if got := report.Document.Results[0].Close; !slices.Equal(got.Acks.Given, []string{"tearout-matched"}) {
		t.Errorf("acks %+v", got.Acks)
	}
}

func TestAnAckThatIsNotTheLastRunsNothing(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.twoAcks()
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	// The files change, which the last ack is left to check.
	c.write("app/main", "2")
	report := c.ack(closeShip, "other-one")
	r := report.Document.Results[0]
	if !r.OK || r.After.Status != "waiting-for-acks" || r.Close != nil || len(c.ran) != 0 || report.Unchanged ||
		!strings.Contains(strings.Join(r.Notes, "; "), "tearout-matched") {
		t.Errorf("result %+v, ran %q", r, c.ran)
	}
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventAck)

	// The same ack again appends nothing (FMT-8).
	before := c.read()
	again := c.ack(closeShip, "other-one")
	if !again.Unchanged || !again.Document.Results[0].OK || c.read() != before {
		t.Errorf("again %+v", again.Document.Results[0])
	}

	c.wantClosed(c.ack(closeShip, "tearout-matched", "other-one", "tearout-matched"), "closed")
	if !slices.Equal(c.ran, []string{"make check"}) || !slices.Equal(c.acks(), []string{"other-one", "tearout-matched"}) {
		t.Errorf("ran %q, acks %q", c.ran, c.acks())
	}
	before = c.read()
	for _, name := range []string{"tearout-matched", "other-one"} {
		closed := c.ack(closeShip, name)
		if !closed.Unchanged || !closed.Document.Results[0].OK || c.read() != before || len(c.ran) != 0 {
			t.Errorf("%s on the closed step: %+v", name, closed.Document.Results[0])
		}
	}
	// A name that was declared after the close was not counted by it.
	c.edit("acks:\n", "acks:\n  - third-one\n")
	before = c.read()
	_ = c.refusedAck(c.ack(closeShip, "other-one", "third-one"), api.CodeStepClosed)
	if c.read() != before {
		t.Errorf("the plan changed:\n%s", c.read())
	}
}

func TestTwoAcksInOneCommandCloseTheStep(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.twoAcks()
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantClosed(c.ack(closeShip, "tearout-matched", "other-one"), "closed")
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventAck, plan.EventAck, plan.EventClose)
}

func TestAnAckAfterAChangeRunsTheGate(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-5/3")

	c := newClose(t)
	c.twoAcks()
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	_ = c.ack(closeShip, "other-one")
	c.write("app/main", "2")
	c.codes = map[string]int{"make check": 1}
	report := c.ack(closeShip, "tearout-matched")
	refusal := c.refusedAck(report, api.CodeGateFailed)
	want := "ratchet done " + c.id(closeShip) + " --plan " + c.scope().Plan
	if !slices.Equal(refusal.Fix, []string{want}) {
		t.Errorf("fix %q, want %q", refusal.Fix, want)
	}
	if got := report.Document.Results[0].Close; got.Status != "working" || len(got.Acks.Given) != 0 {
		t.Errorf("close %+v", got)
	}
	// No row says the ack that was refused, and the failure ends the other.
	if !slices.Equal(c.acks(), []string{"other-one"}) {
		t.Errorf("acks %q", c.acks())
	}
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventAck, plan.EventGate)

	_ = c.refusedUnrun(c.ack(closeShip, "tearout-matched"), api.CodeAckTooEarly)
	c.codes = nil
	after := c.done(closeShip)
	c.wantClosed(after, "waiting-for-acks")
	if got := after.Document.Results[0].Close.Acks; len(got.Given) != 0 {
		t.Errorf("acks %+v", got)
	}
}

// refusedUnrun is refusedAck for a command that runs and appends nothing.
func (c *checkout) refusedUnrun(report *engine.CloseReport, code api.Code) *api.Refusal {
	c.t.Helper()
	rows := c.rowsOf()
	if len(c.ran) != 0 {
		c.t.Errorf("ran %q", c.ran)
	}
	refusal := c.refusedAck(report, code)
	if !slices.Equal(rows, c.rowsOf()) {
		c.t.Errorf("rows %v", c.rowsOf())
	}
	return refusal
}

func TestAnAckAfterAChangeClosesOnANewPass(t *testing.T) {
	t.Parallel()

	c := waiting(t)
	c.write("app/main", "2")
	c.wantClosed(c.ack(closeShip, "tearout-matched"), "closed")
	if !slices.Equal(c.ran, []string{"make check"}) {
		t.Errorf("ran %q", c.ran)
	}
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventGate, plan.EventAck, plan.EventClose)
}

// A repository outside git has no fingerprint, so no pass is reused. A pass
// whose row has none before and none after is still a pass (GATE-8, STA-2), and
// one that lost the fingerprint as it ran is not.
func TestAnAckWithNoFingerprint(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.engine = engine.Engine{}
	c.engine = engine.WithStarter(c.engine, c)
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.codes = map[string]int{"make check": 1}
	report := c.ack(closeShip, "tearout-matched")
	_ = c.refusedAck(report, api.CodeGateFailed)
	if len(c.acks()) != 0 {
		t.Errorf("acks %q", c.acks())
	}
	c.codes = nil
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantClosed(c.ack(closeShip, "tearout-matched"), "closed")
	if !slices.Equal(c.ran, []string{"make check"}) {
		t.Errorf("ran %q", c.ran)
	}
}

func TestAnAckThatIsRefused(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-5/4")
	testutil.Covers(t, "GATE-5/5")

	tests := []struct {
		name  string
		set   func(c *checkout)
		step  int
		names []string
		code  api.Code
		// says is in the message, and fix the start of the fix.
		says string
		fix  string
	}{
		{
			name:  "a step nobody said is done",
			step:  closeShip,
			names: []string{"tearout-matched"},
			code:  api.CodeAckTooEarly,
			fix:   "ratchet done s-",
		},
		{
			name:  "a misspelled name",
			set:   func(c *checkout) { c.done(closeShip) },
			step:  closeShip,
			names: []string{"tearout-match"},
			code:  api.CodeUndeclaredAck,
			says:  "tearout-matched",
		},
		{
			name:  "one name of two is misspelled",
			set:   func(c *checkout) { c.done(closeShip) },
			step:  closeShip,
			names: []string{"tearout-matched", "nope"},
			code:  api.CodeUndeclaredAck,
			says:  "tearout-matched",
		},
		{
			name:  "a misspelled name on a step that is not done",
			step:  closeShip,
			names: []string{"nope"},
			code:  api.CodeUndeclaredAck,
		},
		{
			name:  "a step that needs none",
			step:  closeStream,
			names: []string{"tearout-matched"},
			code:  api.CodeUndeclaredAck,
			says:  "needs none",
		},
		{
			name:  "a closed step that did not count it",
			set:   func(c *checkout) { c.done(closeStream) },
			step:  closeStream,
			names: []string{"tearout-matched"},
			code:  api.CodeStepClosed,
			says:  "closed",
		},
		{
			name: "a todo reset on a waiting step",
			set: func(c *checkout) {
				c.done(closeShip)
				c.change(engine.VerbReset, plan.Parse([]byte(c.content)).Steps()[closeShip].Todos[0].ID)
			},
			step:  closeShip,
			names: []string{"tearout-matched"},
			code:  api.CodeAckTooEarly,
			fix:   "ratchet done s-",
		},
		{
			name: "a line that looks like a todo",
			set: func(c *checkout) {
				c.done(closeShip)
				c.edit("Tag it\n", "Tag it\n- [X ] Push it\n")
			},
			step:  closeShip,
			names: []string{"tearout-matched"},
			code:  api.CodeUnknownMark,
		},
		{
			name: "a step block that cannot be read",
			set: func(c *checkout) {
				c.done(closeShip)
				c.edit("acks:\n", "akcs:\n")
			},
			step:  closeShip,
			names: []string{"tearout-matched"},
			code:  api.CodeUnreadableBlock,
		},
		{
			name: "a parked plan",
			set: func(c *checkout) {
				c.done(closeShip)
				c.append(closeShip, plan.Row{
					At:     at(0),
					Event:  plan.EventPark,
					By:     plan.RoleUser,
					Reason: "set aside",
				})
			},
			step:  closeShip,
			names: []string{"tearout-matched"},
			code:  api.CodeParked,
			says:  "set aside",
			fix:   "ratchet plan append unpark ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			if tt.set != nil {
				tt.set(c)
			}
			// A refusal comes before the gate, which changed files would run.
			c.write("app/main", "2")
			before := c.read()
			refusal := c.refusedAck(c.ack(tt.step, tt.names...), tt.code)
			if c.read() != before || len(c.ran) != 0 {
				t.Errorf("ran %q, or the plan changed:\n%s", c.ran, c.read())
			}
			if !strings.Contains(refusal.Message, tt.says) {
				t.Errorf("message %q", refusal.Message)
			}
			if tt.fix != "" && (len(refusal.Fix) != 1 || !strings.HasPrefix(refusal.Fix[0], tt.fix)) {
				t.Errorf("fix %q", refusal.Fix)
			}
		})
	}
}

func TestAnAckTakesAStep(t *testing.T) {
	t.Parallel()

	c := waiting(t)
	todo := plan.Parse([]byte(c.content)).Steps()[closeShip].Todos[0].ID
	_, err := c.engine.CloseStep(t.Context(), c.scope(), engine.StepClose{
		Step: todo,
		Acks: []string{"tearout-matched"},
		Caller: engine.Caller{
			By: plan.RoleUser,
		},
	})
	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeWrongKind {
		t.Errorf("error %v", err)
	}
}

func TestAParkedPlanRefusesEachChangeOfItsWork(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-7/1")

	c := waiting(t)
	c.append(closeShip, plan.Row{
		At:     at(0),
		Event:  plan.EventPark,
		By:     plan.RoleUser,
		Reason: "set aside",
	})
	steps := plan.Parse([]byte(c.content)).Steps()
	for name, refusal := range map[string]*api.Refusal{
		"ack":   c.refusedAck(c.ack(closeShip, "tearout-matched"), api.CodeParked),
		"done":  c.refusedAck(c.done(closeStream), api.CodeParked),
		"start": c.changeRefused(engine.VerbStart, steps[2].Todos[0].ID),
		"skip":  c.changeRefused(engine.VerbSkip, steps[2].Todos[0].ID),
	} {
		if refusal.Code != api.CodeParked || !strings.Contains(refusal.Message, "set aside") {
			t.Errorf("%s: %+v", name, refusal)
		}
	}
}

// changeRefused changes a todo and returns why that was refused.
func (c *checkout) changeRefused(verb engine.Verb, id string) *api.Refusal {
	c.t.Helper()
	changed, err := c.engine.ChangeTodos(c.t.Context(), c.scope(), engine.TodoChange{
		Verb:   verb,
		IDs:    []string{id},
		Reason: "why",
		Caller: engine.Caller{
			By: plan.RoleAgent,
		},
	})
	if err != nil {
		c.t.Fatal(err)
	}
	if refusal := changed.Results.Results[0].Error; refusal != nil {
		return refusal
	}
	c.t.Error("the todo was changed")
	return &api.Refusal{}
}

func TestACanceledAckWritesNoAck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change makes the last ack run the gate, and more adds a second ack.
		change bool
		more   bool
		// during is set for a cancel while the gate runs, and hook for one after
		// it passed. With neither, the context is canceled from the start.
		during bool
		hook   bool
	}{
		{
			name: "before the command, on the recorded pass",
		},
		{
			name:   "before the command, with files changed",
			change: true,
		},
		{
			name: "before the command, with more to give",
			more: true,
		},
		{
			name:   "while the gate runs",
			change: true,
			during: true,
		},
		{
			name:   "after the gate passed",
			change: true,
			hook:   true,
		},
		{
			name: "after the recorded pass still held",
			hook: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			if tt.more {
				c.twoAcks()
			}
			c.done(closeShip)
			if tt.change {
				c.write("app/main", "2")
			}
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			command := engine.StepClose{
				Step: c.id(closeShip),
				Acks: []string{"tearout-matched"},
				Caller: engine.Caller{
					By: plan.RoleUser,
				},
				Env: []string{"RATCHET_GATE_SLOTS=0"},
			}
			switch {
			case tt.during:
				c.during = func(string) { cancel() }
			case tt.hook:
				command.BeforeClose = func(context.Context, *engine.GateCheck) error {
					cancel()
					return nil
				}
			default:
				cancel()
			}
			// A cancel that keeps a fingerprint from being taken is an error of
			// the command, as it is of done.
			report, err := c.engine.CloseStep(ctx, c.scope(), command)
			switch {
			case err != nil:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("error %v", err)
				}
			default:
				r := report.Document.Results[0]
				if r.OK || len(report.Failures) != 1 || !strings.Contains(report.Failures[0].Error(), "canceled") {
					t.Errorf("result %+v, failures %v", r, report.Failures)
				}
			}
			if len(c.acks()) != 0 || slices.Contains(c.rowsOf(), plan.EventClose) {
				t.Errorf("rows %v", c.rowsOf())
			}
			c.during = nil
			if got := c.status(closeShip); got != "waiting-for-acks" {
				t.Errorf("status %s", got)
			}
		})
	}
}

func TestAHookThatRefusesTheAckKeepsTheRowsOfTheGate(t *testing.T) {
	t.Parallel()

	c := waiting(t)
	c.write("app/main", "2")
	report := c.doneWith(t.Context(), engine.StepClose{
		Step: c.id(closeShip),
		Acks: []string{"tearout-matched"},
		Caller: engine.Caller{
			By: plan.RoleUser,
		},
		BeforeClose: func(context.Context, *engine.GateCheck) error {
			return &api.Refusal{
				Code:    api.CodeGateFailed,
				Message: "the sweep found a gap",
			}
		},
	})
	_ = c.refusedAck(report, api.CodeGateFailed)
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventGate)
}

// The plan can change while the gate of the last ack runs (CON-6).
func TestAPlanChangedWhileAnAcksGateRanGetsNoAck(t *testing.T) {
	t.Parallel()

	ship := func(c *checkout) plan.Section { return plan.Parse([]byte(c.content)).Steps()[closeShip] }
	failure := func(c *checkout) plan.Row {
		code := 1
		app := "1111111111111111111111111111111111111111"
		return plan.Row{
			At:     at(1),
			Event:  plan.EventGate,
			Run:    "make check",
			Repo:   "app",
			Dir:    ".",
			Exit:   &code,
			Before: map[string]*string{"app": &app},
			After:  map[string]*string{"app": &app},
		}
	}
	tests := []struct {
		name string
		edit func(c *checkout)
		code api.Code
	}{
		{
			name: "a claim is reworded",
			edit: func(c *checkout) { c.edit("claim: the tearout matches", "claim: the tearout is gone") },
			code: api.CodeGateEdited,
		},
		{
			name: "an ack is added",
			edit: func(c *checkout) { c.twoAcks() },
			code: api.CodeGateEdited,
		},
		{
			name: "a gate is added",
			edit: func(c *checkout) { c.edit("acks:\n", "gates:\n  - {run: make web, repo: web}\nacks:\n") },
			code: api.CodeGateEdited,
		},
		{
			name: "a todo is added",
			edit: func(c *checkout) { c.edit("Tag it\n", "Tag it\n- [ ] Push it\n") },
			code: api.CodeGateEdited,
		},
		{
			name: "a todo is reset",
			edit: func(c *checkout) { c.change(engine.VerbReset, ship(c).Todos[0].ID) },
			code: api.CodeGateEdited,
		},
		{
			name: "the step is reopened",
			edit: func(c *checkout) {
				c.append(closeShip, plan.Row{
					At:     at(1),
					Event:  plan.EventReopen,
					By:     plan.RoleUser,
					Reason: "not yet",
				})
			},
			code: api.CodeGateEdited,
		},
		{
			name: "a gate of the step failed",
			edit: func(c *checkout) { c.append(closeShip, failure(c)) },
			code: api.CodeGateEdited,
		},
		{
			name: "the step is retitled",
			edit: func(c *checkout) { c.edit("## Ship", "## Ship it") },
			code: api.CodeIDChanged,
		},
		{
			name: "the plan is parked",
			edit: func(c *checkout) {
				c.append(closeShip, plan.Row{
					At:     at(1),
					Event:  plan.EventPark,
					By:     plan.RoleUser,
					Reason: "set aside",
				})
			},
			code: api.CodeParked,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := waiting(t)
			c.write("app/main", "2")
			c.during = func(string) { tt.edit(c) }
			report := c.ack(closeShip, "tearout-matched")
			_ = c.wantNoAck(report, tt.code)
		})
	}
}

// Another process can close the step while the gate of an ack runs.
func TestAStepClosedWhileAnAcksGateRan(t *testing.T) {
	t.Parallel()

	for _, counted := range []bool{true, false} {
		c := waiting(t)
		c.write("app/main", "2")
		var done atomic.Bool
		c.during = func(string) {
			if !done.CompareAndSwap(false, true) {
				return
			}
			c.during = nil
			if counted {
				c.wantClosed(c.ack(closeShip, "tearout-matched"), "closed")
				return
			}
			// A close that needed no ack, by a plan that had the list removed.
			c.edit("acks:\n  - {name: tearout-matched, claim: the tearout matches}\n", "")
			c.wantClosed(c.done(closeShip), "closed")
		}
		report := c.ack(closeShip, "tearout-matched")
		closes := 0
		for _, event := range c.rowsOf() {
			if event == plan.EventClose {
				closes++
			}
		}
		r := report.Document.Results[0]
		switch {
		case closes != 1:
			t.Errorf("%d close rows\n%s", closes, c.read())
		case counted && (!r.OK || !slices.Equal(c.acks(), []string{"tearout-matched"})):
			t.Errorf("result %+v, acks %q", r, c.acks())
		case !counted && (r.Error == nil || r.Error.Code != api.CodeStepClosed || len(c.acks()) != 0):
			t.Errorf("result %+v %+v, acks %q", r, r.Error, c.acks())
		}
	}
}

// Another ack can be recorded between the read and the write of an ack that was
// not the last, which is then the last.
func TestAnAckThatBecomesTheLastClosesTheStep(t *testing.T) {
	t.Parallel()

	for _, change := range []bool{false, true} {
		c := newClose(t)
		c.twoAcks()
		c.wantClosed(c.done(closeShip), "waiting-for-acks")
		if change {
			c.write("app/main", "2")
		}
		var gave atomic.Bool
		c.engine.Run = func(string) (*api.Run, error) {
			if gave.CompareAndSwap(false, true) {
				c.append(closeShip, plan.Row{
					At:    at(1),
					Event: plan.EventAck,
					By:    plan.RoleUser,
					Ack:   "other-one",
				})
			}
			return nil, nil
		}
		c.wantClosed(c.ack(closeShip, "tearout-matched"), "closed")
		if !slices.Equal(c.acks(), []string{"other-one", "tearout-matched"}) ||
			slices.Contains(c.ran, "make check") != change {
			t.Errorf("acks %q, ran %q", c.acks(), c.ran)
		}
	}
}

func TestWhatEndsAnAck(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-4/4")
	testutil.Covers(t, "STA-4/7")

	tests := []struct {
		name string
		end  func(c *checkout)
		// given is set when the earlier ack still counts.
		given bool
	}{
		{
			name: "a reopen",
			end: func(c *checkout) {
				c.append(closeShip, plan.Row{
					At:     at(1),
					Event:  plan.EventReopen,
					By:     plan.RoleUser,
					Reason: "not yet",
				})
			},
		},
		{
			name: "a failed gate",
			end: func(c *checkout) {
				c.write("app/main", "2")
				c.codes = map[string]int{"make check": 1}
				c.gated(closeShip)
				c.codes = nil
			},
		},
		{
			name:  "a change of the files",
			end:   func(c *checkout) { c.write("app/main", "2") },
			given: true,
		},
		{
			name: "a gate added",
			end: func(c *checkout) {
				c.edit("acks:\n", "gates:\n  - {run: make web, repo: web}\nacks:\n")
			},
			given: true,
		},
		{
			name: "an ack added",
			end: func(c *checkout) {
				c.edit("acks:\n", "acks:\n  - third-one\n")
			},
			given: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			c.twoAcks()
			c.wantClosed(c.done(closeShip), "waiting-for-acks")
			_ = c.ack(closeShip, "other-one")
			tt.end(c)
			after := c.done(closeShip)
			c.wantClosed(after, "waiting-for-acks")
			if got := slices.Contains(after.Document.Results[0].Close.Acks.Given, "other-one"); got != tt.given {
				t.Errorf("given %t, want %t\n%s", got, tt.given, c.read())
			}
		})
	}
}

// A retitled step has another ID, so it has no rows. Its pass is found again,
// and its acks are not.
func TestARetitledStepClosesAgainWithoutRunningItsGate(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-5/2")

	c := waiting(t)
	c.wantClosed(c.ack(closeShip, "tearout-matched"), "closed")
	c.edit("## Ship", "## Ship it")
	id := plan.Parse([]byte(c.read())).Steps()[closeShip].ID
	again := c.doneStep(id)
	c.wantClosed(again, "waiting-for-acks")
	if len(c.ran) != 0 || len(again.Document.Results[0].Close.Acks.Given) != 0 {
		t.Errorf("ran %q, acks %+v", c.ran, again.Document.Results[0].Close.Acks)
	}
	given := c.doneWith(t.Context(), engine.StepClose{
		Step: id,
		Acks: []string{"tearout-matched"},
		Caller: engine.Caller{
			By: plan.RoleUser,
		},
	})
	c.wantClosed(given, "closed")
	if len(c.ran) != 0 {
		t.Errorf("ran %q", c.ran)
	}
}

// Two copies of a plan can be merged with a reopen of one side above the last
// ack and the close of the other (CON-10).
func TestAMergedReopenLeavesTheCloseNotBacked(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-10/3")

	c := newClose(t)
	c.twoAcks()
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	_ = c.ack(closeShip, "other-one")
	base := len(plan.Parse([]byte(c.read())).Rows)
	before := c.read()
	c.wantClosed(c.ack(closeShip, "tearout-matched"), "closed")
	theirs := plan.Parse([]byte(c.read())).Rows[base:]

	c.write("plan.md", before)
	c.append(closeShip, plan.Row{
		At:     at(1),
		Event:  plan.EventReopen,
		By:     plan.RoleUser,
		Reason: "not yet",
	})
	merged, err := plan.AppendRows(theirs...).Apply([]byte(c.read()))
	if err != nil {
		t.Fatal(err)
	}
	c.write("plan.md", string(merged))

	notBacked := func() bool {
		checked, err := c.engine.Check(t.Context(), c.scope(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(checked.Findings.Findings, func(f api.Finding) bool {
			return f.Code == api.FindingCodeCloseUnbacked
		})
	}
	if !notBacked() || c.status(closeShip) == "closed" {
		t.Errorf("status %s\n%s", c.status(closeShip), c.read())
	}
	// The ack above the reopen no longer counts.
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantClosed(c.ack(closeShip, "other-one"), "closed")
	if notBacked() {
		t.Errorf("still not backed\n%s", c.read())
	}
}

// The plan can change between the read and the write of an ack that runs no
// gate, and what refuses it then writes nothing.
func TestAPlanChangedBeforeAnAckWasWritten(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		edit func(c *checkout)
		code api.Code
	}{
		{
			name: "a claim is reworded",
			edit: func(c *checkout) { c.edit("claim: the tearout matches", "claim: the tearout is gone") },
			code: api.CodeGateEdited,
		},
		{
			name: "the step is reopened",
			edit: func(c *checkout) {
				c.append(closeShip, plan.Row{
					At:     at(1),
					Event:  plan.EventReopen,
					By:     plan.RoleUser,
					Reason: "not yet",
				})
			},
			code: api.CodeGateEdited,
		},
		{
			name: "the plan is parked",
			edit: func(c *checkout) {
				c.append(closeShip, plan.Row{
					At:     at(1),
					Event:  plan.EventPark,
					By:     plan.RoleUser,
					Reason: "set aside",
				})
			},
			code: api.CodeParked,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			c.twoAcks()
			c.wantClosed(c.done(closeShip), "waiting-for-acks")
			// The view of the plan asks for the run, after the plan was read.
			var changed atomic.Bool
			c.engine.Run = func(string) (*api.Run, error) {
				if changed.CompareAndSwap(false, true) {
					tt.edit(c)
				}
				return nil, nil
			}
			_ = c.wantNoAck(c.ack(closeShip, "other-one"), tt.code)
		})
	}
}

// A run that starts before an agent's ack is written refuses it.
func TestARunThatStartsBeforeAnAckIsWritten(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.twoAcks()
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	// The run starts as the write takes the lock.
	var started atomic.Bool
	c.engine = engine.WithWriter(c.engine, files.Writer{
		Hook: func(s files.Step) {
			if s == files.StepLocked {
				started.Store(true)
			}
		},
	})
	c.engine.Run = func(string) (*api.Run, error) {
		if started.Load() {
			return &api.Run{}, nil
		}
		return nil, nil
	}
	report := c.doneWith(t.Context(), engine.StepClose{
		Step: c.id(closeShip),
		Acks: []string{"other-one"},
		Caller: engine.Caller{
			By: plan.RoleAgent,
		},
	})
	_ = c.wantNoAck(report, api.CodeNotAllowed)
}

// A cancel that comes while an ack is being written, which runs no gate, writes
// nothing.
func TestAnAckCanceledAtItsWrite(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.twoAcks()
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	c.engine = engine.WithWriter(c.engine, files.Writer{
		Hook: func(s files.Step) {
			if s == files.StepLocked {
				cancel()
			}
		},
	})
	report := c.doneWith(ctx, engine.StepClose{
		Step: c.id(closeShip),
		Acks: []string{"other-one"},
		Caller: engine.Caller{
			By: plan.RoleUser,
		},
	})
	if r := report.Document.Results[0]; r.OK || len(report.Failures) != 1 || len(c.acks()) != 0 {
		t.Errorf("result %+v, failures %v, acks %q", r, report.Failures, c.acks())
	}
}

// A retitled step with no acks closes again without running its gates,
// backed by the gate rows recorded under the old ID (ID-5).
func TestARetitledStepWithoutAcksClosesAgainWithoutRunningItsGate(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-5/2")

	c := newClose(t)
	c.wantClosed(c.done(closeStream), "closed")
	c.edit("## Stream", "## Stream it")
	id := plan.Parse([]byte(c.read())).Steps()[closeStream].ID
	again := c.doneStep(id)
	c.wantClosed(again, "closed")
	if len(c.ran) != 0 {
		t.Errorf("ran %q", c.ran)
	}
}
