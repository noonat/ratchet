package engine_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// The steps of testdata/close/plan.md. The gate of the first is make check in
// app and make web in web, with two todos in progress. The second runs make
// check and needs the ack tearout-matched.
const (
	closeStream = iota
	closeShip
)

// newClose returns a checkout with testdata/close/plan.md as its plan.
func newClose(t *testing.T) *checkout {
	t.Helper()
	c, _ := newCheckout(t, "plan.md")
	content, err := os.ReadFile("testdata/close/plan.md")
	if err != nil {
		t.Fatal(err)
	}
	c.content = string(content)
	c.write("plan.md", c.content)
	c.engine = engine.WithStarter(c.engine, c)
	return c
}

func (c *checkout) scope() scope.Request { return scope.Request{Dir: c.dir, Plan: c.plan} }

// read returns the plan file.
func (c *checkout) read() string {
	c.t.Helper()
	content, err := os.ReadFile(c.plan)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(content)
}

// edit replaces one text of the plan file.
func (c *checkout) edit(old, replacement string) {
	c.t.Helper()
	content := c.read()
	if !strings.Contains(content, old) {
		c.t.Errorf("the plan holds no %q:\n%s", old, content)
	}
	c.write("plan.md", strings.Replace(content, old, replacement, 1))
}

// id returns the ID of the nth step of the plan as it was written.
func (c *checkout) id(step int) string { return stepID(c.content, step) }

// append writes rows of the step into the plan file, as another process would.
func (c *checkout) append(step int, rows ...plan.Row) {
	c.t.Helper()
	for i := range rows {
		if rows[i].Event.OfStep() {
			rows[i].Step, rows[i].Title = c.id(step), plan.Parse([]byte(c.content)).Steps()[step].Title
		}
		if rows[i].Event == plan.EventAck {
			rows[i].Channel = "cli"
		}
		if rows[i].By == "" {
			rows[i].By = plan.RoleRatchet
		}
	}
	changed, err := plan.AppendRows(rows...).Apply([]byte(c.read()))
	if err != nil {
		c.t.Errorf("appending rows: %v", err)
		return
	}
	c.write("plan.md", string(changed))
}

func (c *checkout) done(step int) *engine.CloseReport {
	c.t.Helper()
	return c.doneWith(c.t.Context(), engine.StepClose{Step: c.id(step)})
}

func (c *checkout) doneWith(ctx context.Context, s engine.StepClose) *engine.CloseReport {
	c.t.Helper()
	c.ran = nil
	if s.Caller.By == "" {
		s.Caller.By = plan.RoleAgent
	}
	if s.Env == nil {
		s.Env = []string{"RATCHET_GATE_SLOTS=0"}
	}
	report, err := c.engine.CloseStep(ctx, c.scope(), s)
	if err != nil {
		c.t.Fatal(err)
	}
	slices.Sort(c.ran)
	return report
}

// rowsOf returns the events of the rows of the plan file, in order.
func (c *checkout) rowsOf() []plan.Event {
	c.t.Helper()
	p := plan.Parse([]byte(c.read()))
	if len(p.Errors) > 0 {
		c.t.Fatal(p.Errors)
	}
	var events []plan.Event
	for _, row := range p.Rows {
		events = append(events, row.Event)
	}
	return events
}

func (c *checkout) wantRows(events ...plan.Event) {
	c.t.Helper()
	if got := c.rowsOf(); !slices.Equal(got, events) {
		c.t.Errorf("the rows are %v, want %v\n%s", got, events, c.read())
	}
}

// wantClosed checks that the step closed, with the status it was left in.
func (c *checkout) wantClosed(report *engine.CloseReport, status string) {
	c.t.Helper()
	r := report.Document.Results[0]
	if !r.OK || r.Error != nil || r.Close == nil || r.Close.Status != status || r.After == nil || r.After.Status != status {
		c.t.Errorf("result %+v, close %+v, failures %v, want %s", r, r.Close, report.Failures, status)
	}
}

// wantRefused checks that the close was refused with the code, and that no row
// says the step closed or that it waits for acks.
func (c *checkout) wantRefused(report *engine.CloseReport, code api.Code) *api.Refusal {
	c.t.Helper()
	r := report.Document.Results[0]
	if r.OK || r.After != nil || r.Error == nil || r.Error.Code != code || len(report.Failures) != 1 {
		c.t.Errorf("result %+v, error %+v, failures %v, want %s", r, r.Error, report.Failures, code)
	}
	for _, event := range c.rowsOf() {
		if event == plan.EventClose || event == plan.EventChecked {
			c.t.Errorf("the plan has a %s row:\n%s", event, c.read())
		}
	}
	if r.Error == nil {
		return &api.Refusal{}
	}
	return r.Error
}

// marks returns the marks of the plan's todos.
func (c *checkout) marks() string {
	c.t.Helper()
	of := map[plan.State]string{
		plan.StateOpen: " ", plan.StateInProgress: "/", plan.StateDone: "x", plan.StateSkipped: "-",
	}
	var b strings.Builder
	for _, s := range plan.Parse([]byte(c.read())).Steps() {
		for _, todo := range s.Todos {
			b.WriteString(of[todo.State])
		}
	}
	return b.String()
}

func TestAStepWithTodosInProgressClosesWithOneDone(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-3/2")
	testutil.Covers(t, "CON-4/1")
	testutil.Covers(t, "CON-6/4")

	c := newClose(t)
	var renames []string
	c.engine = engine.WithWriter(c.engine, files.Writer{Hook: func(s files.Step) {
		if s == files.StepRenamed {
			renames = append(renames, c.read())
		}
	}})
	report := c.done(closeStream)
	c.wantClosed(report, "closed")
	r := report.Document.Results[0]
	if !slices.Equal(c.ran, []string{"make check", "make web"}) || r.Before.Status != "working" || len(r.Close.Gates) != 2 {
		t.Errorf("ran %q, result %+v", c.ran, r)
	}
	if c.marks() != "xx/ " {
		t.Errorf("marks %q", c.marks())
	}
	// One rename holds the marks, the gate's rows and the close.
	if len(renames) != 1 || renames[0] != c.read() {
		t.Fatalf("%d renames", len(renames))
	}
	c.wantRows(plan.EventGate, plan.EventGate, plan.EventClose)
	rows := plan.Parse([]byte(c.read())).Rows
	closing := rows[2]
	if closing.By != plan.RoleRatchet || len(closing.Relied) != 2 || len(closing.Trees) != 2 || len(closing.Acks) != 0 ||
		!closing.Relied[0].At.Equal(rows[0].At) || closing.Relied[0].Step != c.id(closeStream) || closing.Relied[0].Reused {
		t.Errorf("close %+v", closing)
	}
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "Stream the rows") || !strings.Contains(r.Notes[0], "Count them") {
		t.Errorf("notes %q", r.Notes)
	}

	again := c.done(closeStream)
	r = again.Document.Results[0]
	if !r.OK || !again.Unchanged || r.Close != nil || len(c.ran) != 0 || len(renames) != 1 {
		t.Errorf("a done on a closed step: %+v, ran %q, %d renames", r, c.ran, len(renames))
	}
}

func TestAStepWithAnOpenTodoRunsNothing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-3/1")
	testutil.Covers(t, "GATE-5/1")
	testutil.Covers(t, "ENG-2/4")

	c := newClose(t)
	c.edit("- [/] Count them", "- [ ] Count them")
	before := c.read()
	c.engine.Git = func() (git.Git, error) {
		t.Error("git was asked for")
		return nil, errors.New("no git")
	}
	report := c.done(closeStream)
	refusal := c.wantRefused(report, api.CodeOpenTodos)
	if len(c.ran) != 0 || c.read() != before {
		t.Errorf("ran %q, or the plan changed", c.ran)
	}
	start := "ratchet start " + c.id(closeStream)
	if len(refusal.Items) != 1 || refusal.Items[0].Title != "Count them" ||
		!strings.Contains(refusal.Message, refusal.Items[0].ID) || !strings.HasPrefix(refusal.Fix[0], start) {
		t.Errorf("refusal %+v", refusal)
	}
}

// Each case is a gate that did not prove the step, and none of them may leave a
// close or checked row.
func TestAGateThatDidNotPassClosesNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// end is how make check ends, and code what it exits with.
		end  proc.End
		code int
		// change is made while make web runs.
		change func(c *checkout)
		code_  api.Code
		rows   []plan.Event
	}{
		{
			name:  "a command that failed",
			end:   proc.EndExited,
			code:  1,
			code_: api.CodeGateFailed,
			rows:  []plan.Event{plan.EventGate, plan.EventGate},
		},
		{
			name:  "a command that timed out",
			end:   proc.EndTimedOut,
			code_: api.CodeGateFailed,
			rows:  []plan.Event{plan.EventGate, plan.EventGate},
		},
		{
			name:  "a command that was killed",
			end:   proc.EndSignaled,
			code_: api.CodeGateFailed,
			rows:  []plan.Event{plan.EventGate, plan.EventGate},
		},
		{
			name:  "a command that could not start",
			code_: api.CodeGateFailed,
			rows:  []plan.Event{plan.EventGate, plan.EventGate},
		},
		{
			name:   "files that changed while it ran",
			end:    proc.EndExited,
			change: func(c *checkout) { c.write("app/main", "2") },
			code_:  api.CodeGateFailed,
			rows:   []plan.Event{plan.EventGate, plan.EventGate},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			c.engine = engine.WithStarter(c.engine, starting(func(p gate.Process) proc.Result {
				if p.Command == "make check" {
					return proc.Result{End: tt.end, Code: tt.code}
				}
				if tt.change != nil {
					tt.change(c)
				}
				return proc.Result{End: proc.EndExited}
			}))
			report := c.done(closeStream)
			refusal := c.wantRefused(report, tt.code_)
			c.wantRows(tt.rows...)
			if c.marks() != "xx/ " || report.Document.Results[0].Close.Status != "working" {
				t.Errorf("marks %q, close %+v", c.marks(), report.Document.Results[0].Close)
			}
			if !strings.HasPrefix(refusal.Fix[0], "ratchet done "+c.id(closeStream)) {
				t.Errorf("fix %q", refusal.Fix)
			}
		})
	}
}

// starting is a Starter that is one function.
type starting func(gate.Process) proc.Result

// A result with no end is a command that could not start.
func (s starting) Run(_ context.Context, p gate.Process) (proc.Result, error) {
	result := s(p)
	if result.End == 0 {
		return result, errors.New("no such program")
	}
	return result, nil
}

func TestACommandThatWasNotRunClosesNothing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-3/3")

	c := newClose(t)
	c.edit("{run: make web, repo: web}", "{run: make web, repo: app}")
	c.codes["make check"] = 1
	report := c.done(closeStream)
	_ = c.wantRefused(report, api.CodeGateFailed)
	c.wantRows(plan.EventGate)
	outcomes := report.Document.Results[0].Close.Gates
	if len(outcomes) != 2 || outcomes[1].Outcome != api.OutcomeNotRun || c.marks() != "xx/ " {
		t.Errorf("gates %+v, marks %q", outcomes, c.marks())
	}
}

// What another process does to the plan while the gate runs.
func TestAPlanChangedWhileTheGateRanIsNotClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(c *checkout)
		code   api.Code
		// marks are those left, and empty when the step's todos are finished.
		marks string
		// written says whether the gate's rows are.
		unwritten bool
		// step is the step closed, and closeStream by default.
		step int
	}{
		{
			name:   "a command of the gate edited",
			change: func(c *checkout) { c.edit("run: make web", "run: make lint") },
			code:   api.CodeGateEdited,
		},
		{
			name:   "a command of the plan's gate added",
			change: func(c *checkout) { c.edit("gates:\n", "gates:\n  - {run: make lint, repo: app}\n") },
			code:   api.CodeGateEdited,
		},
		{
			name:   "a timeout edited",
			change: func(c *checkout) { c.edit("repo: web}", "repo: web, timeout: 5m}") },
			code:   api.CodeGateEdited,
		},
		{
			name: "an ack added",
			change: func(c *checkout) {
				c.edit("  - {run: make web, repo: web}\n", "  - {run: make web, repo: web}\nacks: [reviewed]\n")
			},
			code: api.CodeGateEdited,
		},
		{
			name:   "an ack's claim edited",
			change: func(c *checkout) { c.edit("the tearout matches", "the tearout is close") },
			code:   api.CodeGateEdited,
			step:   closeShip,
			marks:  "//x ",
		},
		{
			name:   "a todo reset",
			change: func(c *checkout) { c.edit("- [/] Count them", "- [ ] Count them") },
			code:   api.CodeGateEdited,
			marks:  "x / ",
		},
		{
			name:   "a todo skipped",
			change: func(c *checkout) { c.edit("- [/] Count them", "- [-] Count them") },
			code:   api.CodeGateEdited,
			marks:  "x-/ ",
		},
		{
			name:   "a todo finished",
			change: func(c *checkout) { c.edit("- [/] Count them", "- [x] Count them") },
			code:   api.CodeGateEdited,
		},
		{
			name:   "a todo added",
			change: func(c *checkout) { c.edit("- [/] Count them", "- [/] Count them\n- [/] And these") },
			code:   api.CodeGateEdited,
			marks:  "xx// ",
		},
		{
			name:   "a line that looks like a todo added",
			change: func(c *checkout) { c.edit("- [/] Count them", "- [/] Count them\n- [?] And these") },
			code:   api.CodeUnknownMark,
		},
		{
			name: "the step reopened",
			change: func(c *checkout) {
				c.append(closeStream, plan.Row{At: at(1), Event: plan.EventReopen, By: plan.RoleUser, Reason: "again"})
			},
			code: api.CodeGateEdited,
		},
		{
			name: "the plan parked",
			change: func(c *checkout) {
				c.append(closeStream, plan.Row{At: at(1), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"})
			},
			code:  api.CodeParked,
			marks: "/// ",
		},
		{
			name:      "the step deleted",
			change:    func(c *checkout) { c.edit("## Stream", "## Ship it now") },
			code:      api.CodeIDChanged,
			marks:     "/// ",
			unwritten: true,
		},
		{
			name: "the plan moved",
			change: func(c *checkout) {
				if err := os.Rename(c.plan, c.path("moved.md")); err != nil {
					c.t.Error(err)
				}
			},
			code:      api.CodeIO,
			marks:     "-",
			unwritten: true,
		},
		{
			name:      "the plan made unreadable",
			change:    func(c *checkout) { c.edit("ratchet: 1", "ratchet: [") },
			code:      api.CodeUnreadablePlan,
			marks:     "-",
			unwritten: true,
		},
		{
			name:   "the step's block made unreadable",
			change: func(c *checkout) { c.edit("run: make web", "rnu: make web") },
			code:   api.CodeUnreadableBlock,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			var once sync.Once
			c.during = func(string) {
				once.Do(func() { tt.change(c) })
			}
			report := c.done(tt.step)
			if tt.unwritten {
				r := report.Document.Results[0]
				if r.OK || r.Error == nil || r.Error.Code != tt.code {
					t.Errorf("result %+v, error %+v", r, r.Error)
				}
				if r.Error != nil && !strings.Contains(r.Error.Message, "not in the plan's record") {
					t.Errorf("message %q", r.Error.Message)
				}
				if content, err := os.ReadFile(c.plan); err == nil && strings.Contains(string(content), "## Record") {
					t.Errorf("rows were written:\n%s", content)
				}
			} else {
				_ = c.wantRefused(report, tt.code)
				if !slices.Contains(c.rowsOf(), plan.EventGate) {
					t.Errorf("the gate's rows are not written:\n%s", c.read())
				}
			}
			want := tt.marks
			if want == "" {
				want = "xx/ "
			}
			if want != "-" && c.marks() != want {
				t.Errorf("marks %q, want %q\n%s", c.marks(), want, c.read())
			}
		})
	}
}

func TestAGateBlockEditedWhileItRuns(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-6/1")

	c := newClose(t)
	var once sync.Once
	c.during = func(string) { once.Do(func() { c.edit("run: make web", "run: make lint") }) }
	refusal := c.wantRefused(c.done(closeStream), api.CodeGateEdited)
	if !strings.Contains(refusal.Message, "the plan changed while the gate ran; run the close again") ||
		!strings.Contains(c.read(), "run: make lint") {
		t.Errorf("refusal %+v\n%s", refusal, c.read())
	}
	c.wantRows(plan.EventGate, plan.EventGate)
}

func TestATodoResetWhileTheGateRuns(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-6/3")

	c := newClose(t)
	var once sync.Once
	c.during = func(string) {
		once.Do(func() {
			// The reset goes through the command, as another process would.
			todo := plan.Parse([]byte(c.content)).Steps()[closeStream].Todos[1]
			reset := engine.TodoChange{Verb: engine.VerbReset, IDs: []string{todo.ID}, Caller: engine.Caller{By: plan.RoleAgent}}
			if _, err := c.engine.ChangeTodos(context.Background(), c.scope(), reset); err != nil {
				t.Error(err)
			}
		})
	}
	refusal := c.wantRefused(c.done(closeStream), api.CodeGateEdited)
	if !strings.Contains(refusal.Message, "the plan changed while the gate ran; run the close again") || c.marks() != "x / " {
		t.Errorf("refusal %+v, marks %q", refusal, c.marks())
	}
}

func TestATodoIsMarkedWhileAGateRuns(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-6/2")

	c := newClose(t)
	var once sync.Once
	c.during = func(string) {
		once.Do(func() {
			todo := plan.Parse([]byte(c.content)).Steps()[2].Todos[0]
			start := engine.TodoChange{
				Verb: engine.VerbStart, IDs: []string{todo.ID}, OutOfOrder: true,
				Caller: engine.Caller{By: plan.RoleAgent},
			}
			changed, err := c.engine.ChangeTodos(context.Background(), c.scope(), start)
			if err != nil || changed.Results.Results[0].Error != nil {
				t.Error(err, changed)
			}
			if c.marks() != "////" {
				t.Errorf("marks %q while the gate runs", c.marks())
			}
		})
	}
	c.wantClosed(c.done(closeStream), "closed")
	if c.marks() != "xx//" {
		t.Errorf("marks %q", c.marks())
	}
}

func TestRowsWrittenWhileTheGateRanAreKept(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-3/2")

	c := newClose(t)
	var once sync.Once
	c.during = func(string) {
		once.Do(func() {
			c.append(closeShip, plan.Row{At: at(1), Event: plan.EventAck, By: plan.RoleUser, Ack: "tearout-matched"})
		})
	}
	report := c.done(closeShip)
	c.wantClosed(report, "closed")
	c.wantRows(plan.EventAck, plan.EventGate, plan.EventClose)
	if acks := report.Document.Results[0].Close.Acks; !slices.Equal(acks.Given, []string{"tearout-matched"}) {
		t.Errorf("acks %+v", acks)
	}
}

func TestAFailureRecordedWhileAReusedPassWasReliedOnRefusesTheClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-6/5")

	c := newClose(t)
	// make check has a pass that the close reuses, and make web runs.
	c.codes["make web"] = 1
	_ = c.wantRefused(c.done(closeStream), api.CodeGateFailed)
	delete(c.codes, "make web")
	rows := plan.Parse([]byte(c.read())).Rows
	failed := rows[0]
	code := 1
	failed.Exit, failed.At, failed.Millis = &code, failed.At.Add(time.Hour), 1
	var once sync.Once
	c.during = func(string) { once.Do(func() { c.append(closeStream, failed) }) }
	report := c.done(closeStream)
	_ = c.wantRefused(report, api.CodeGateEdited)
	if !slices.Equal(c.ran, []string{"make web"}) {
		t.Errorf("ran %q", c.ran)
	}
}

func TestAnotherCloseWhileTheGateRanWritesNoSecondRow(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	var once sync.Once
	c.during = func(string) {
		once.Do(func() {
			other := engine.WithStarter(c.engine, starting(func(gate.Process) proc.Result {
				return proc.Result{End: proc.EndExited}
			}))
			if _, err := other.CloseStep(context.Background(), c.scope(), engine.StepClose{Step: c.id(closeStream), Env: []string{"RATCHET_GATE_SLOTS=0"}}); err != nil {
				t.Error(err)
			}
		})
	}
	report := c.done(closeStream)
	c.wantClosed(report, "closed")
	c.wantRows(plan.EventGate, plan.EventGate, plan.EventClose, plan.EventGate, plan.EventGate)
}

func TestAStepWaitsForItsAck(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-3/4")
	testutil.Covers(t, "STA-4/3")

	c := newClose(t)
	report := c.done(closeShip)
	c.wantClosed(report, "waiting-for-acks")
	c.wantRows(plan.EventGate, plan.EventChecked)
	r := report.Document.Results[0]
	if !slices.Equal(r.Close.Acks.Declared, []string{"tearout-matched"}) || len(r.Close.Acks.Given) != 0 ||
		!strings.Contains(strings.Join(r.Notes, "\n"), "tearout-matched") {
		t.Errorf("result %+v, close %+v", r, r.Close)
	}
	listed := detail(t, c.engine, c.scope(), "plan").Steps[closeShip]
	if listed.Status != "waiting-for-acks" {
		t.Errorf("listed %+v", listed)
	}

	// The passes hold, so there is no second row.
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantRows(plan.EventGate, plan.EventChecked)
	if len(c.ran) != 0 {
		t.Errorf("ran %q", c.ran)
	}

	c.write("app/main", "2")
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventGate, plan.EventChecked)

	// The passes of a gate that ran on other files are reused, and the checked
	// row does not hold them, so done records them in another.
	c.write("app/main", "3")
	if _, err := c.engine.RunGate(t.Context(), c.scope(), engine.GateCommand{Step: c.id(closeShip), Env: []string{"RATCHET_GATE_SLOTS=0"}}); err != nil {
		t.Fatal(err)
	}
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	if len(c.ran) != 0 {
		t.Errorf("ran %q", c.ran)
	}
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventGate, plan.EventChecked, plan.EventGate, plan.EventChecked)
}

func TestAReopenedStepIsWorkingUntilDone(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-4/4")
	testutil.Covers(t, "STA-4/5")

	c := newClose(t)
	c.append(closeShip, plan.Row{At: at(1), Event: plan.EventAck, By: plan.RoleUser, Ack: "tearout-matched"})
	c.wantClosed(c.done(closeShip), "closed")
	reopen := engine.Append{
		Event: plan.EventReopen, Target: c.id(closeShip), Reason: "again", Caller: engine.Caller{By: plan.RoleUser},
	}
	if _, err := c.engine.Append(t.Context(), c.scope(), reopen); err != nil {
		t.Fatal(err)
	}
	status := func() string { return detail(t, c.engine, c.scope(), "plan").Steps[closeShip].Status }
	if status() != "working" {
		t.Errorf("%s after the reopen", status())
	}
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
}

func TestACloseThatReusesAPassSaysSo(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.append(closeShip, plan.Row{At: at(1), Event: plan.EventAck, By: plan.RoleUser, Ack: "tearout-matched"})
	// The command is that of the other step's plan gate.
	c.codes["make web"] = 1
	_ = c.wantRefused(c.done(closeStream), api.CodeGateFailed)
	report := c.done(closeShip)
	c.wantClosed(report, "closed")
	run := report.Document.Results[0].Close.Gates[0]
	rows := plan.Parse([]byte(c.read())).Rows
	closing := rows[len(rows)-1]
	if len(c.ran) != 0 || run.Outcome != api.OutcomeReused || run.At != rows[1].At.Format(time.RFC3339) &&
		run.At != rows[2].At.Format(time.RFC3339) {
		t.Errorf("ran %q, run %+v", c.ran, run)
	}
	if len(closing.Relied) != 1 || !closing.Relied[0].Reused || closing.Relied[0].Step != c.id(closeStream) {
		t.Errorf("close %+v", closing)
	}
}

func TestAGateWithNoCommandClosesOnDone(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.edit("gates:\n  - {run: make check, repo: app}\n", "")
	c.edit("```ratchet\ngates:\n  - {run: make web, repo: web}\n```\n", "")
	c.wantClosed(c.done(closeStream), "closed")
	c.wantRows(plan.EventClose)
}

func TestWhatRefusesACloseBeforeTheGate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(c *checkout)
		code   api.Code
		// line is in the message or the refusal.
		line bool
	}{
		{
			name: "a parked plan",
			change: func(c *checkout) {
				c.append(closeStream, plan.Row{At: at(1), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"})
			},
			code: api.CodeParked,
		},
		{
			name:   "a key of the step's block that is misspelled",
			change: func(c *checkout) { c.edit("gates:\n  - {run: make web", "gatse:\n  - {run: make web") },
			code:   api.CodeUnreadableBlock,
			line:   true,
		},
		{
			name:   "a block that is indented wrongly",
			change: func(c *checkout) { c.edit("  - {run: make web, repo: web}", " - {run: make web, repo: web}\n  x: 1") },
			code:   api.CodeUnreadableBlock,
			line:   true,
		},
		{
			name:   "a repository that is not mapped",
			change: func(c *checkout) { c.write("ratchet.json", `{"version": 1, "workspace": {"repos": {"app": "app"}}}`) },
			code:   api.CodeUnmappedRepo,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			tt.change(c)
			before := c.read()
			refusal := c.wantRefused(c.done(closeStream), tt.code)
			if len(c.ran) != 0 || c.read() != before {
				t.Errorf("ran %q, or the plan changed", c.ran)
			}
			if tt.line && refusal.Line == 0 {
				t.Errorf("no line in %+v", refusal)
			}
		})
	}
}

func TestACloseWhileARunHoldsThePlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "RUN-2/3")

	c := newClose(t)
	var held atomic.Bool
	held.Store(true)
	c.engine.Run = func(string) (*api.Run, error) {
		if !held.Load() {
			return nil, nil
		}
		return &api.Run{}, nil
	}
	before := c.read()
	for _, by := range []plan.Role{plan.RoleUser, plan.RoleAgent} {
		report := c.doneWith(t.Context(), engine.StepClose{Step: c.id(closeStream), Caller: engine.Caller{By: by}})
		_ = c.wantRefused(report, api.CodeHeldByRun)
	}
	if len(c.ran) != 0 || c.read() != before {
		t.Errorf("ran %q, or the plan changed", c.ran)
	}
	todo := plan.Parse([]byte(c.content)).Steps()[closeStream].Todos[0]
	finish := engine.TodoChange{Verb: engine.VerbDone, IDs: []string{todo.ID}, Caller: engine.Caller{By: plan.RoleAgent}}
	changed, err := c.engine.ChangeTodos(t.Context(), c.scope(), finish)
	if err != nil || !changed.Results.Results[0].OK {
		t.Error(err, changed)
	}

	// A run that starts while the gate runs refuses the close at the write.
	held.Store(false)
	c.during = func(string) { held.Store(true) }
	_ = c.wantRefused(c.done(closeStream), api.CodeHeldByRun)
	c.wantRows(plan.EventGate, plan.EventGate)
	if c.marks() != "xx/ " {
		t.Errorf("marks %q", c.marks())
	}
}

func TestTheHookBetweenThePassAndTheWrite(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	var passed []bool
	hook := func(refusal error) engine.StepClose {
		return engine.StepClose{
			Step: c.id(closeStream),
			BeforeClose: func(_ context.Context, check *engine.GateCheck) error {
				passed = append(passed, check.Passed)
				return refusal
			},
		}
	}
	c.codes["make web"] = 1
	c.doneWith(t.Context(), hook(nil))
	if len(passed) != 0 {
		t.Errorf("the hook was called for a gate that failed")
	}
	delete(c.codes, "make web")
	scope := &api.Refusal{Code: api.CodeGateFailed, Message: "outside the step"}
	refusal := c.wantRefused(c.doneWith(t.Context(), hook(scope)), api.CodeGateFailed)
	c.wantRows(plan.EventGate, plan.EventGate, plan.EventGate)
	if refusal.Message != "outside the step" {
		t.Errorf("refusal %+v", refusal)
	}
	_ = c.wantRefused(c.doneWith(t.Context(), hook(errors.New("the scope is unknown"))), api.CodeIO)
	c.wantClosed(c.doneWith(t.Context(), hook(nil)), "closed")
	if !slices.Equal(passed, []bool{true, true, true}) {
		t.Errorf("passed %v", passed)
	}
}

func TestACanceledCloseWritesNoRowForItsCommand(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-2/5")

	c := newClose(t)
	c.append(closeStream, plan.Row{At: at(1), Event: plan.EventAck, By: plan.RoleUser, Ack: "reviewed"})
	c.edit("  - {run: make web, repo: web}\n", "  - {run: make web, repo: web}\nacks: [reviewed]\n")
	c.content = c.read()
	c.codes["make web"] = 1
	_ = c.wantRefused(c.done(closeStream), api.CodeGateFailed)
	delete(c.codes, "make web")
	// The failure ended the ack, which is given again.
	c.append(closeStream, plan.Row{At: at(2), Event: plan.EventAck, By: plan.RoleUser, Ack: "reviewed"})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.during = func(string) { cancel() }
	c.engine = engine.WithStarter(c.engine, canceling{checkout: c})
	report := c.doneWith(ctx, engine.StepClose{Step: c.id(closeStream)})
	r := report.Document.Results[0]
	if r.OK || r.Error != nil || len(report.Failures) != 1 {
		t.Errorf("result %+v, failures %v", r, report.Failures)
	}
	c.wantRows(plan.EventAck, plan.EventGate, plan.EventGate, plan.EventAck)

	c.during, c.engine = nil, engine.WithStarter(c.engine, c)
	done := c.done(closeStream)
	c.wantClosed(done, "closed")
	// The pass of before the cancel is reused.
	if !slices.Equal(c.ran, []string{"make web"}) || !slices.Equal(done.Document.Results[0].Close.Acks.Given, []string{"reviewed"}) {
		t.Errorf("ran %q, close %+v", c.ran, done.Document.Results[0].Close)
	}
}

// A cancel that comes between the gate and the write closes nothing.
func TestACancelAfterTheGatePassedClosesNothing(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	report := c.doneWith(ctx, engine.StepClose{
		Step: c.id(closeStream),
		BeforeClose: func(context.Context, *engine.GateCheck) error {
			cancel()
			return nil
		},
	})
	if r := report.Document.Results[0]; r.OK || r.Error != nil || len(report.Failures) != 1 {
		t.Errorf("result %+v, failures %v", r, report.Failures)
	}
	c.wantRows(plan.EventGate, plan.EventGate)
}

func TestADoneAfterAGateRunsOnlyWhatNoPassHoldsFor(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-6/2")

	c := newClose(t)
	c.gated(closeStream)
	c.wantClosed(c.done(closeStream), "closed")
	if len(c.ran) != 0 {
		t.Errorf("ran %q", c.ran)
	}
}

// Each case of FMT-10 keeps the step from closing, and the refusal names the
// line.
func TestAnUnreadablePartOfAPlanNamesItsLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		old  string
		new  string
		// line is one of the plan file as changed.
		line int
	}{
		{
			name: "front matter",
			old:  "repos: [app, web]",
			new:  "repos: [app, web]\ncolour: red",
			line: 5,
		},
		{
			name: "a step block",
			old:  "  - {run: make web",
			new:  "  - {rum: make web",
			line: 15,
		},
		{
			name: "a block above the first step",
			old:  "# Export\n",
			new:  "# Export\n\n```ratchet\ngates: []\n```\n",
			line: 11,
		},
		{
			name: "a merge conflict marker",
			old:  "- [/] Count them",
			new:  "- [/] Count them\n\n<<<<<<< ours",
			line: 21,
		},
		{
			name: "a fence inside a fenced block",
			old:  "- [/] Count them",
			new:  "- [/] Count them\n\n```\n```sh\n```",
			line: 22,
		},
		{
			name: "a fence with no end",
			old:  "- [ ] Announce it",
			new:  "- [ ] Announce it\n\n```",
			line: 34,
		},
		{
			name: "text that is not UTF-8",
			old:  "Count them",
			new:  "Count \xff them",
			line: 19,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			c.edit(tt.old, tt.new)
			before := c.read()
			report, err := c.engine.CloseStep(t.Context(), c.scope(), engine.StepClose{Step: c.id(closeStream), Env: []string{"RATCHET_GATE_SLOTS=0"}})
			var refusal *api.Refusal
			switch {
			case err != nil && !errors.As(err, &refusal):
				t.Fatal(err)
			case err == nil:
				refusal = report.Document.Results[0].Error
			}
			if refusal == nil || refusal.Line != tt.line {
				t.Errorf("refusal %+v, want line %d", refusal, tt.line)
			}
			if len(c.ran) != 0 || c.read() != before {
				t.Errorf("ran %q, or the plan changed", c.ran)
			}
		})
	}
}

func TestATypoInOneStepsBlockLeavesTheOthersClosable(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/2")

	c := newClose(t)
	c.edit("acks:\n  - {name: tearout-matched", "akcs:\n  - {name: tearout-matched")
	c.content = c.read()
	before := c.read()
	refusal := c.wantRefused(c.done(closeShip), api.CodeUnreadableBlock)
	if refusal.Line != 24 || c.read() != before {
		t.Errorf("refusal %+v, or the plan changed", refusal)
	}
	for _, verb := range []engine.Verb{engine.VerbReset, engine.VerbStart, engine.VerbDone} {
		todo := plan.Parse([]byte(c.content)).Steps()[closeShip].Todos[0]
		change := engine.TodoChange{
			Verb: verb, IDs: []string{todo.ID}, OutOfOrder: true, Caller: engine.Caller{By: plan.RoleAgent},
		}
		changed, err := c.engine.ChangeTodos(t.Context(), c.scope(), change)
		if err != nil || !changed.Results.Results[0].OK {
			t.Fatal(verb, err, changed)
		}
	}
	c.wantClosed(c.done(closeStream), "closed")
}

func TestAStepWithAMistypedMarkIsNotClosed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/8")

	c := newClose(t)
	c.edit("- [/] Count them", "- [/] Count them\n- [?] And these")
	before := c.read()
	refusal := c.wantRefused(c.done(closeStream), api.CodeUnknownMark)
	if refusal.Line != 20 || len(c.ran) != 0 || c.read() != before {
		t.Errorf("refusal %+v, ran %q, or the plan changed", refusal, c.ran)
	}
	// The line is in no other step's section, neither one below nor one above.
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.edit("- [?] And these\n", "")
	c.edit("- [ ] Announce it", "- [ ] Announce it\n- [?] And these")
	c.wantClosed(c.done(closeStream), "closed")
}

// gated runs ratchet gate on the step.
func (c *checkout) gated(step int) {
	c.t.Helper()
	if _, err := c.engine.RunGate(c.t.Context(), c.scope(), engine.GateCommand{Step: c.id(step), Env: []string{"RATCHET_GATE_SLOTS=0"}}); err != nil {
		c.t.Fatal(err)
	}
}

// newStreamed returns a checkout of testdata/gate/plan.md, whose first step has
// three commands, each in a directory of its own.
func newStreamed(t *testing.T) (*checkout, *gitfake.Fake) {
	t.Helper()
	c, fake := newCheckout(t, "plan.md")
	c.engine = engine.WithStarter(c.engine, c)
	return c, fake
}

func TestAPassThenACloseRunsWhatTheChangeEnded(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/1")
	testutil.Covers(t, "GATE-7/2")
	testutil.Covers(t, "GATE-7/3")
	testutil.Covers(t, "GATE-7/4")

	tests := []struct {
		name   string
		change func(c *checkout)
		ran    []string
	}{
		{
			name:   "no change",
			change: func(*checkout) {},
		},
		{
			name:   "an edit of a tracked file",
			change: func(c *checkout) { c.write("app/main", "2") },
			ran:    everyCommand,
		},
		{
			name:   "a new untracked file",
			change: func(c *checkout) { c.write("web/new", "1") },
			ran:    everyCommand,
		},
		{
			name:   "a change of an ignored file",
			change: func(c *checkout) { c.write("app/cache", "2") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, fake := newStreamed(t)
			fake.Ignore(c.path("app"), "cache")
			c.write("app/cache", "1")
			c.gated(stepStream)
			tt.change(c)
			c.wantClosed(c.done(stepStream), "closed")
			if !slices.Equal(c.ran, tt.ran) {
				t.Errorf("ran %q, want %q", c.ran, tt.ran)
			}
		})
	}
}

func TestAPassDuringWhichAFileWasEditedIsRunAgain(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/5")

	c, _ := newStreamed(t)
	var once sync.Once
	c.during = func(string) { once.Do(func() { c.write("app/main", "2") }) }
	c.gated(stepStream)
	c.wantClosed(c.done(stepStream), "closed")
	if !slices.Equal(c.ran, everyCommand) {
		t.Errorf("ran %q", c.ran)
	}
}

func TestACloseAfterAFixRunsWhatFailed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/6")

	for _, edited := range []bool{false, true} {
		c, _ := newStreamed(t)
		c.codes["make web"] = 1
		_ = c.wantRefused(c.done(stepStream), api.CodeGateFailed)
		delete(c.codes, "make web")
		want := []string{"make web"}
		if edited {
			c.write("web/main", "2")
			want = everyCommand
		}
		c.wantClosed(c.done(stepStream), "closed")
		if !slices.Equal(c.ran, want) {
			t.Errorf("edited %t: ran %q, want %q", edited, c.ran, want)
		}
	}
}

func TestACloseAfterAFailureOnTheSameFilesRunsTheCommand(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/7")

	c, _ := newStreamed(t)
	c.gated(stepStream)
	c.codes["make docs"] = 1
	c.gated(stepStream)
	delete(c.codes, "make docs")
	c.wantClosed(c.done(stepStream), "closed")
	if !slices.Equal(c.ran, []string{"make docs"}) {
		t.Errorf("ran %q", c.ran)
	}
}

func TestAStepThatSharesAGateWaitsOnThePassOfTheOther(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/8")

	c := newClose(t)
	c.wantClosed(c.done(closeStream), "closed")
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	rows := plan.Parse([]byte(c.read())).Rows
	checked := rows[len(rows)-1]
	if len(c.ran) != 0 || checked.Event != plan.EventChecked || len(checked.Relied) != 1 ||
		checked.Relied[0].Step != c.id(closeStream) || !checked.Relied[0].Reused {
		t.Errorf("ran %q, row %+v", c.ran, checked)
	}
}

func TestAFailureRecordedDuringAGateIsRunByTheNextClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/10")

	c := newClose(t)
	code := 1
	var once sync.Once
	c.during = func(string) {
		once.Do(func() {
			trees := map[string]*string{"app": nil, "web": nil}
			c.append(closeStream, plan.Row{
				At: time.Now().UTC().Truncate(time.Second), Event: plan.EventGate,
				Run: "make check", Repo: "app", Dir: ".", Exit: &code, Before: trees, After: trees,
			})
		})
	}
	c.gated(closeStream)
	c.during = nil
	c.wantClosed(c.done(closeStream), "closed")
	if !slices.Equal(c.ran, []string{"make check"}) {
		t.Errorf("ran %q", c.ran)
	}
}

func TestACommandKilledByItsTimeoutIsAFailure(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-2/4")

	c := newClose(t)
	c.engine = engine.WithStarter(c.engine, starting(func(p gate.Process) proc.Result {
		if p.Command == "make web" {
			return proc.Result{End: proc.EndTimedOut}
		}
		return proc.Result{End: proc.EndExited}
	}))
	_ = c.wantRefused(c.done(closeStream), api.CodeGateFailed)
	rows := plan.Parse([]byte(c.read())).Rows
	if row := rows[1]; row.Run != "make web" || row.Exit != nil || row.Ended != plan.EndedTimedOut ||
		!strings.Contains(c.read(), `"exit":null,"ended":"timed-out"`) {
		t.Errorf("row %+v\n%s", row, c.read())
	}
	c.engine = engine.WithStarter(c.engine, c)
	c.wantClosed(c.done(closeStream), "closed")
	if !slices.Equal(c.ran, []string{"make web"}) {
		t.Errorf("ran %q", c.ran)
	}
}

func TestAGateBeforeDoneLeavesTheStepWorking(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-4/6")

	c := newClose(t)
	c.edit("- [/] Tag it", "- [x] Tag it")
	c.gated(closeShip)
	c.wantRows(plan.EventGate)
	if got := detail(t, c.engine, c.scope(), "plan").Steps[closeShip].Status; got != "working" {
		t.Errorf("the step is %s", got)
	}
}

func TestAFailedGateEndsAnAck(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-4/7")

	c := newClose(t)
	c.append(closeShip, plan.Row{At: at(1), Event: plan.EventAck, By: plan.RoleUser, Ack: "tearout-matched"})
	c.codes["make check"] = 1
	_ = c.wantRefused(c.done(closeShip), api.CodeGateFailed)
	delete(c.codes, "make check")
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
}

func TestASkippedTodoDoesNotKeepItsStepOpen(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-7/1")

	c := newClose(t)
	c.edit("- [/] Count them", "- [x] Count them\n- [x] Check them\n- [-] Sort them")
	c.wantClosed(c.done(closeStream), "closed")
}

func TestABlockAboveTheFirstStepRefusesItsClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/4")

	c := newClose(t)
	c.edit("# Export\n", "# Export\n\n```ratchet\ngates: []\n```\n")
	c.edit("- [/] Count them", "- [ ] Count them")
	todo := plan.Parse([]byte(c.read())).Steps()[closeStream].Todos[1]
	for _, verb := range []engine.Verb{engine.VerbStart, engine.VerbDone} {
		change := engine.TodoChange{Verb: verb, IDs: []string{todo.ID}, Caller: engine.Caller{By: plan.RoleAgent}}
		changed, err := c.engine.ChangeTodos(t.Context(), c.scope(), change)
		if err != nil || !changed.Results.Results[0].OK {
			t.Fatal(verb, err, changed)
		}
	}
	refusal := c.wantRefused(c.done(closeStream), api.CodeUnreadableBlock)
	if refusal.Line != 11 {
		t.Errorf("refusal %+v", refusal)
	}
}

// Without a fingerprint, no pass can be seen to hold, so each done runs the
// gate and records that it was said to be done.
func TestAWaitingStepWithNoFingerprintIsCheckedAgain(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.engine.Git = func() (git.Git, error) { return nil, errors.New("no git") }
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantClosed(c.done(closeShip), "waiting-for-acks")
	c.wantRows(plan.EventGate, plan.EventChecked, plan.EventGate, plan.EventChecked)
}

// Only the todos that were in progress when the gate started are finished,
// since another one is work that no one has said is done (CON-6).
func TestATodoStartedWhileTheGateRanIsNotFinished(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-6/6")

	tests := []struct {
		name string
		// before is the second todo's line when the gate starts, and during
		// runs while it does.
		before string
		during func(c *checkout)
		marks  string
		code   api.Code
	}{
		{
			name:   "a todo that was added",
			before: "- [/] Count them",
			during: func(c *checkout) {
				c.edit("- [/] Count them", "- [/] Count them\n- [ ] Extra")
				c.change(engine.VerbStart, c.id(closeStream))
			},
			marks: "xx// ",
			code:  api.CodeGateEdited,
		},
		{
			name:   "a done todo reset and started again",
			before: "- [x] Count them",
			during: func(c *checkout) {
				todo := plan.Parse([]byte(c.content)).Steps()[closeStream].Todos[1]
				c.change(engine.VerbReset, todo.ID)
				c.change(engine.VerbStart, todo.ID)
			},
			marks: "x// ",
			code:  api.CodeGateEdited,
		},
		// The marks are the same and no row records either command, so it is
		// not seen (CON-6).
		{
			name:   "a todo in progress reset and started again",
			before: "- [/] Count them",
			during: func(c *checkout) {
				todo := plan.Parse([]byte(c.content)).Steps()[closeStream].Todos[1]
				c.change(engine.VerbReset, todo.ID)
				c.change(engine.VerbStart, todo.ID)
			},
			marks: "xx/ ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			c.edit("- [/] Count them", tt.before)
			c.content = c.read()
			var once sync.Once
			c.during = func(string) { once.Do(func() { tt.during(c) }) }
			report := c.done(closeStream)
			if tt.code == "" {
				c.wantClosed(report, "closed")
			} else {
				_ = c.wantRefused(report, tt.code)
			}
			if c.marks() != tt.marks {
				t.Errorf("marks %q, want %q\n%s", c.marks(), tt.marks, c.read())
			}
		})
	}
}

// change runs a command that changes todos, as another process would.
func (c *checkout) change(verb engine.Verb, id string) {
	change := engine.TodoChange{Verb: verb, IDs: []string{id}, Caller: engine.Caller{By: plan.RoleAgent}}
	changed, err := c.engine.ChangeTodos(context.Background(), c.scope(), change)
	if err != nil || !changed.Results.Results[0].OK {
		c.t.Error(verb, id, err, changed)
	}
}

// unread returns a checkout whose plan is testdata/close/unread.md with the
// body in place of its one step's.
func unread(t *testing.T, body string) *checkout {
	t.Helper()
	c := newClose(t)
	content, err := os.ReadFile("testdata/close/unread.md")
	if err != nil {
		t.Fatal(err)
	}
	c.content = strings.Replace(string(content), "BODY", body, 1)
	c.write("plan.md", c.content)
	return c
}

// Each body holds what was meant as a gate that always fails, where it is not
// read, so a close would run nothing (FMT-10).
func TestGatesThatAreNotReadRefuseTheClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/6")

	const gate = `gates: ["false"]`
	fenced := func(info string) string { return "```" + info + "\n" + gate + "\n```" }
	tests := []struct {
		name string
		body string
		// after follows the step's todo.
		after string
	}{
		{
			name: "a fence indented by four spaces",
			body: "Text.\n\n    ```ratchet\n    " + gate + "\n    ```",
		},
		{
			name: "a fence indented by a tab",
			body: "Text.\n\n\t```ratchet\n\t" + gate + "\n\t```",
		},
		{
			name: "a misspelled fence indented",
			body: "Text.\n\n    ```rachet\n    gatse: [make]\n    ```",
		},
		{
			name: "a fence under details",
			body: "<details>\n" + fenced("ratchet") + "\n</details>",
		},
		{
			name: "a fence under div",
			body: "<div>\n" + fenced("ratchet") + "\n</div>",
		},
		{
			name: "rat chet",
			body: fenced("rat chet"),
		},
		{
			name: "r atchet",
			body: fenced("r atchet"),
		},
		{
			name: "rcht",
			body: fenced("rcht"),
		},
		{
			name: "ratcheting",
			body: fenced("ratcheting"),
		},
		{
			name: "yaml",
			body: fenced("yaml"),
		},
		{
			name: "yml",
			body: fenced("yml"),
		},
		{
			name: "gates",
			body: fenced("gates"),
		},
		{
			name: "no info string",
			body: fenced(""),
		},
		{
			name: "indented code",
			body: "Text.\n\n    " + gate,
		},
		{
			name: "html",
			body: "<div>\n" + gate + "\n</div>",
		},
		{
			name: "a comment",
			body: "<!--\n" + gate + "\n-->",
		},
		{
			name: "a paragraph",
			body: gate,
		},
		{
			name: "a paragraph over lines",
			body: "gates:\n  - \"false\"",
		},
		{
			name: "between lines of dashes",
			body: "---\n" + gate + "\n---",
		},
		{
			name: "between lines of dashes, after another key",
			body: "---\nacks: [reviewed]\n" + gate + "\n---",
		},
		{
			name: "two backticks",
			body: "``ratchet\n" + gate + "\n``",
		},
		{
			name: "quotes",
			body: "'''ratchet\n" + gate + "\n'''",
		},
		{
			name: "a quoted key",
			body: `"gates": ["false"]`,
		},
		{
			name: "in a quote",
			body: "> " + gate,
		},
		{
			name: "in a list",
			body: "- " + gate,
		},
		{
			name: "indented code beside a step block",
			body: "```ratchet\nacks: [reviewed]\n```\n\nText.\n\n    ```ratchet\n    " + gate + "\n    ```",
		},
		{
			name: "HTML beside a step block",
			body: "```ratchet\nacks: [reviewed]\n```\n\n<div>\n```ratchet\n" + gate + "\n```\n</div>",
		},
		{
			name:  "above a step whose heading is a line of dashes and that has a block",
			body:  gate,
			after: "\nShip\n----\n\n```ratchet\n```\n\n- [x] Tag it\n",
		},
		{
			name:  "after the todos",
			body:  "Text.",
			after: "\n" + gate + "\n",
		},
		{
			name:  "after the todos, above a line of dashes",
			body:  "Text.",
			after: "\n" + gate + "\n---\n",
		},
		{
			name:  "after the todos, under another key",
			body:  "Text.",
			after: "\nacks: [x]\n" + gate + "\n---\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := unread(t, tt.body)
			c.content += tt.after
			c.write("plan.md", c.content)
			step := plan.Parse([]byte(c.content)).Steps()[0]
			before := c.read()
			refusal := c.wantRefused(c.doneStep(step.ID), api.CodeUnreadableBlock)
			// The line is that of the fence or of the key.
			lines := strings.Split(before, "\n")
			if refusal.Line < 1 || refusal.Line > len(lines) ||
				!strings.Contains(lines[refusal.Line-1], "gat") && !strings.Contains(lines[refusal.Line-1], "```") {
				t.Errorf("line %d of %+v", refusal.Line, refusal)
			}
			if !strings.Contains(refusal.Message, "was not read") || !strings.Contains(refusal.Message, "```ratchet") {
				t.Errorf("message %q", refusal.Message)
			}
			if len(c.ran) != 0 || c.read() != before {
				t.Errorf("ran %q, or the plan changed", c.ran)
			}
			checked, err := c.engine.Check(t.Context(), c.scope(), nil)
			if err != nil || len(checked.Findings.Findings) == 0 ||
				checked.Findings.Findings[0].Code != api.FindingCodeUnreadableBlock {
				t.Errorf("check %v %+v", err, checked)
			}
			// Work on the todos goes on.
			c.change(engine.VerbDone, step.Todos[0].ID)
		})
	}
}

func TestWhatMentionsGatesAndIsAllowed(t *testing.T) {
	t.Parallel()

	const block = "```ratchet\nacks: [reviewed]\n```\n\n"
	tests := []struct {
		name string
		body string
		// after is appended to the plan.
		after string
		want  string
	}{
		{
			name: "prose",
			body: "The plan's gates run here. Its `gates:` key is in front matter.",
			want: "closed",
		},
		{
			name: "a yaml fence with no gates key",
			body: "```yaml\nrepos: [app]\n```",
			want: "closed",
		},
		{
			name:  "an example in Decisions",
			body:  "Text.",
			after: "\n## Decisions\n\n```yaml\ngates: [make]\n```\n\n    ```ratchet\n    gates: [make]\n    ```\n",
			want:  "closed",
		},
		{
			name: "an example beside a block",
			body: block + "```yaml\ngates: [make]\n```\n\ngates: [make]",
			want: "waiting-for-acks",
		},
		{
			name: "another fence in indented code",
			body: "Text.\n\n    ```sh\n    make\n    ```",
			want: "closed",
		},
		{
			name:  "a section with no todo",
			body:  "Text.",
			after: "\n## Notes\n\ngates: [make]\n",
			want:  "closed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := unread(t, tt.body)
			c.content += tt.after
			c.write("plan.md", c.content)
			c.wantClosed(c.doneStep(plan.Parse([]byte(c.content)).Steps()[0].ID), tt.want)
		})
	}
}

func (c *checkout) doneStep(id string) *engine.CloseReport {
	c.t.Helper()
	return c.doneWith(c.t.Context(), engine.StepClose{Step: id})
}

// Neither a misspelled gate key nor a block that is indented wrongly lets a
// step close (AGC-11).
func TestNoCommandClosesAStepWhoseGateIsNotKnown(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-11/1")

	c := unread(t, "```ratchet\ngatse: [make]\n```")
	c.content += "\n## Ship\n\n    ```ratchet\n    gates: [make]\n    ```\n\n- [x] Tag it\n"
	c.write("plan.md", c.content)
	before := c.read()
	for _, step := range plan.Parse([]byte(c.content)).Steps() {
		_ = c.wantRefused(c.doneStep(step.ID), api.CodeUnreadableBlock)
		_, err := c.engine.RunGate(t.Context(), c.scope(), engine.GateCommand{Step: step.ID, Env: []string{"RATCHET_GATE_SLOTS=0"}})
		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != api.CodeUnreadableBlock {
			t.Errorf("gate of %s: %v", step.ID, err)
		}
	}
	if len(c.ran) != 0 || c.read() != before {
		t.Errorf("ran %q, or the plan changed", c.ran)
	}
}

// The fix that open todos are refused with starts them, or ends what would
// refuse that start (ORD-1), so it is not refused itself.
func TestTheFixForOpenTodosWorks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// count and tag are the marks of a todo of each step.
		count string
		tag   string
		step  int
		// fix is the start of the fix, and target the step that it is for.
		fix    string
		target int
	}{
		{
			name:   "nothing above",
			count:  " ",
			tag:    "/",
			step:   closeStream,
			fix:    "ratchet start ",
			target: closeStream,
		},
		{
			name:   "a step above with an open todo",
			count:  " ",
			tag:    " ",
			step:   closeShip,
			fix:    "ratchet start ",
			target: closeStream,
		},
		{
			name:   "a step above with every todo started",
			count:  "/",
			tag:    " ",
			step:   closeShip,
			fix:    "ratchet done ",
			target: closeStream,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClose(t)
			c.edit("- [/] Count them", "- ["+tt.count+"] Count them")
			c.edit("- [/] Tag it", "- ["+tt.tag+"] Tag it")
			c.content = c.read()
			refusal := c.wantRefused(c.done(tt.step), api.CodeOpenTodos)
			want := tt.fix + c.id(tt.target) + " "
			if len(refusal.Fix) != 1 || !strings.HasPrefix(refusal.Fix[0], want) {
				t.Fatalf("fix %q, want %q", refusal.Fix, want)
			}
			if tt.fix == "ratchet done " {
				c.wantClosed(c.done(tt.target), "closed")
				return
			}
			c.change(engine.VerbStart, c.id(tt.target))
		})
	}
}

// Nothing but a user's ack ends the hold of a step that waits for one.
func TestTheFixForOpenTodosBehindAWaitingStepListsThePlan(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.edit("  - {run: make web, repo: web}\n", "  - {run: make web, repo: web}\nacks: [reviewed]\n")
	c.edit("- [/] Tag it", "- [ ] Tag it")
	c.content = c.read()
	c.wantClosed(c.done(closeStream), "waiting-for-acks")
	r := c.done(closeShip).Document.Results[0]
	if r.Error == nil || r.Error.Code != api.CodeOpenTodos || len(r.Error.Fix) != 1 ||
		!strings.HasPrefix(r.Error.Fix[0], "ratchet list ") {
		t.Errorf("result %+v, error %+v", r, r.Error)
	}
}

// A gates line with a line of dashes under it is a heading, so the todos below
// it are in a step of its own, after Decisions too.
func TestAStepUnderAnUnderlinedGatesKeyIsNotClosed(t *testing.T) {
	t.Parallel()

	c := unread(t, "Text.")
	c.content += "\n## Decisions\n\ngates: [\"false\"]\n---\n\n- [x] Tag it\n"
	c.write("plan.md", c.content)
	steps := plan.Parse([]byte(c.content)).Steps()
	_ = c.wantRefused(c.doneStep(steps[1].ID), api.CodeUnreadableBlock)
}

// Closing a later step with an open todo behind a step whose todos are all
// done but which waits for acks lists the plan, not the close (ORD-1).
func TestTheFixForOpenTodosBehindAWaitingForAcksStepListsThePlan(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	c.edit("  - {run: make web, repo: web}\n", "  - {run: make web, repo: web}\nacks: [reviewed]\n")
	c.edit("- [/] Tag it", "- [ ] Tag it")
	c.content = c.read()
	c.wantClosed(c.done(closeStream), "waiting-for-acks")
	r := c.done(closeShip).Document.Results[0]
	if r.Error == nil || r.Error.Code != api.CodeOpenTodos || len(r.Error.Fix) != 1 ||
		!strings.HasPrefix(r.Error.Fix[0], "ratchet list ") {
		t.Errorf("result %+v, error %+v", r, r.Error)
	}
}
