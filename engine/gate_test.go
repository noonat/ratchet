package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// The steps of testdata/gate/plan.md. The gate of the first is make check in
// app, make web in web and make docs in app/docs, in that order. The second runs
// make check alone.
const (
	stepStream = iota
	stepShip
)

var everyCommand = []string{"make check", "make docs", "make web"}

// checkout is a workspace with the repositories app and web and one plan. Its
// gate commands start no process: each exits as codes says, and calls during
// first.
type checkout struct {
	t         *testing.T
	dir       string
	plan      string
	content   string
	rows      []plan.Row
	workspace *scope.Workspace
	engine    engine.Engine

	mu     sync.Mutex
	ran    []string
	codes  map[string]int
	during func(run string)
}

func (c *checkout) path(name string) string { return filepath.Join(c.dir, name) }

func (c *checkout) write(name, content string) {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Dir(c.path(name)), 0o755); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(c.path(name), []byte(content), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

// files makes the workspace's folders and files, with the plan at the name.
func (c *checkout) files(planName string) {
	c.t.Helper()
	dir, err := filepath.EvalSymlinks(c.t.TempDir())
	if err != nil {
		c.t.Fatal(err)
	}
	c.dir, c.plan = dir, filepath.Join(dir, planName)
	content, err := os.ReadFile("testdata/gate/plan.md")
	if err != nil {
		c.t.Fatal(err)
	}
	c.content, c.codes = string(content), map[string]int{}
	c.write("ratchet.json", `{"version": 1, "workspace": {"repos": {"app": "app", "web": "web"}}}`)
	c.write("app/main", "1")
	c.write("app/docs/index", "1")
	c.write("web/main", "1")
	c.write(planName, c.content)
}

func (c *checkout) open() {
	c.t.Helper()
	w, err := scope.Find(scope.Request{Dir: c.dir})
	if err != nil || w == nil {
		c.t.Fatal(w, err)
	}
	c.workspace = w
}

// newCheckout returns a checkout whose repositories are those of a fake git, and
// the fake.
func newCheckout(t *testing.T, planName string) (*checkout, *gitfake.Fake) {
	t.Helper()
	c := &checkout{t: t}
	c.files(planName)
	fake := gitfake.New(t)
	for _, repo := range []string{"app", "web"} {
		fake.Init(c.path(repo))
		fake.CommitAll(c.path(repo))
	}
	c.engine = engine.Engine{Git: func() (git.Git, error) { return fake, nil }}
	c.open()
	return c, fake
}

// Run is the Starter of the checkout.
func (c *checkout) Run(_ context.Context, p gate.Process) (proc.Result, error) {
	c.mu.Lock()
	c.ran = append(c.ran, p.Command)
	code, during := c.codes[p.Command], c.during
	c.mu.Unlock()
	if during != nil {
		during(p.Command)
	}
	return proc.Result{End: proc.EndExited, Code: code}, nil
}

// request is for the step, with the plan as the record now has it.
func (c *checkout) request(step int) engine.GateRequest {
	c.t.Helper()
	content := c.content
	if len(c.rows) > 0 {
		content = record(c.t, content, c.rows...)
	}
	c.write(strings.TrimPrefix(c.plan, c.dir), content)
	parsed := plan.Parse([]byte(content))
	return engine.GateRequest{
		Plan: parsed, Step: parsed.Steps()[step], File: c.plan, Workspace: c.workspace,
		Reuse: true, Env: []string{"RATCHET_GATE_SLOTS=0"}, Starter: c,
	}
}

// send checks the gate and keeps its rows, as a close would write them.
func (c *checkout) send(ctx context.Context, q engine.GateRequest) *engine.GateCheck {
	c.t.Helper()
	c.ran = nil
	result, err := c.engine.CheckGate(ctx, q)
	if err != nil {
		c.t.Fatal(err)
	}
	c.rows = append(c.rows, result.Rows...)
	slices.Sort(c.ran)
	return result
}

func (c *checkout) check(step int) *engine.GateCheck {
	c.t.Helper()
	return c.send(c.t.Context(), c.request(step))
}

// gate is check without reuse, as ratchet gate asks for it (GATE-6).
func (c *checkout) gate(step int) *engine.GateCheck {
	c.t.Helper()
	q := c.request(step)
	q.Reuse = false
	return c.send(c.t.Context(), q)
}

func (c *checkout) wantRan(result *engine.GateCheck, passed bool, commands ...string) {
	c.t.Helper()
	if !slices.Equal(c.ran, commands) || result.Passed != passed {
		c.t.Errorf("ran %q and passed %t, want %q and %t\n%+v", c.ran, result.Passed, commands, passed, result.Runs)
	}
}

func outcomesOf(result *engine.GateCheck) []api.Outcome {
	var all []api.Outcome
	for _, run := range result.Runs {
		all = append(all, run.Outcome)
	}
	return all
}

func TestAPassIsReusedWhileNothingChanged(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	first := c.check(stepStream)
	c.wantRan(first, true, everyCommand...)
	again := c.check(stepStream)
	c.wantRan(again, true)
	if len(again.Rows) != 0 || len(again.Relied) != 3 || len(first.Relied) != 3 {
		t.Fatalf("rows %v, relied %v", again.Rows, again.Relied)
	}
	for i, relied := range again.Relied {
		row, run := first.Rows[i], again.Runs[i]
		if !relied.Reused || first.Relied[i].Reused || relied.Step != row.Step || !relied.At.Equal(row.At) ||
			relied.Run != row.Run || relied.Repo != row.Repo || relied.Dir != row.Dir {
			t.Errorf("relied %+v for the row %+v", relied, row)
		}
		if run.Outcome != api.OutcomeReused || run.At != row.At.Format("2006-01-02T15:04:05Z") || run.Seconds != 0 || run.Exit != nil {
			t.Errorf("run %+v", run)
		}
	}
	if len(again.Trees) != 2 || again.Trees["app"] == nil || *again.Trees["app"] != *first.Rows[0].After["app"] {
		t.Errorf("trees %v", again.Trees)
	}
}

func TestWhatEndsAReuse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(c *checkout, fake *gitfake.Fake)
		reused bool
	}{
		{
			name:   "an edit of a tracked file",
			change: func(c *checkout, _ *gitfake.Fake) { c.write("app/main", "2") },
			reused: false,
		},
		{
			name:   "an edit in the other repository",
			change: func(c *checkout, _ *gitfake.Fake) { c.write("web/main", "2") },
			reused: false,
		},
		{
			name:   "a new untracked file",
			change: func(c *checkout, _ *gitfake.Fake) { c.write("app/new", "1") },
			reused: false,
		},
		{
			name: "a file that is gone",
			change: func(c *checkout, _ *gitfake.Fake) {
				if err := os.Remove(c.path("app/main")); err != nil {
					c.t.Fatal(err)
				}
			},
			reused: false,
		},
		// GATE-8 does not see it.
		{
			name: "a change of an ignored file",
			change: func(c *checkout, fake *gitfake.Fake) {
				c.write("app/cache", "2")
			},
			reused: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, fake := newCheckout(t, "plan.md")
			fake.Ignore(c.path("app"), "cache")
			c.write("app/cache", "1")
			c.wantRan(c.check(stepStream), true, everyCommand...)
			tt.change(c, fake)
			if tt.reused {
				c.wantRan(c.check(stepStream), true)
			} else {
				c.wantRan(c.check(stepStream), true, everyCommand...)
			}
		})
	}
}

// Each case starts from the record of one pass, which is reused, and breaks one
// condition of GATE-7 in it, so the command runs.
func TestEachBrokenConditionRunsTheCommand(t *testing.T) {
	t.Parallel()

	other := strings.Repeat("0", 40)
	one := 1
	both := func(value *string) func(*plan.Row) []plan.Row {
		return func(r *plan.Row) []plan.Row {
			r.Before, r.After = map[string]*string{"app": value}, map[string]*string{"app": value}
			return []plan.Row{*r}
		}
	}
	change := func(edit func(*plan.Row)) func(*plan.Row) []plan.Row {
		return func(r *plan.Row) []plan.Row {
			edit(r)
			return []plan.Row{*r}
		}
	}
	tests := []struct {
		name   string
		broken func(pass *plan.Row) []plan.Row
	}{
		{
			name:   "no row",
			broken: func(*plan.Row) []plan.Row { return nil },
		},
		{
			name:   "another command",
			broken: change(func(r *plan.Row) { r.Run = "make test" }),
		},
		{
			name:   "another repository",
			broken: change(func(r *plan.Row) { r.Repo = "web" }),
		},
		{
			name:   "another directory",
			broken: change(func(r *plan.Row) { r.Dir = "docs" }),
		},
		{
			name:   "a failure",
			broken: change(func(r *plan.Row) { r.Exit = &one }),
		},
		{
			name:   "other files before the run",
			broken: change(func(r *plan.Row) { r.Before = map[string]*string{"app": &other} }),
		},
		{
			name:   "other files than now",
			broken: both(&other),
		},
		{
			name:   "no fingerprint",
			broken: both(nil),
		},
		{
			name:   "no repository",
			broken: change(func(r *plan.Row) { r.Before, r.After = nil, nil }),
		},
		{
			name: "a later failure",
			broken: func(r *plan.Row) []plan.Row {
				later := *r
				later.Exit = &one
				return []plan.Row{*r, later}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := newCheckout(t, "plan.md")
			c.check(stepShip)
			c.wantRan(c.check(stepShip), true)
			c.rows = tt.broken(&c.rows[0])
			c.wantRan(c.check(stepShip), true, "make check")
		})
	}
}

func TestAPassDuringWhichFilesChangedIsNotReused(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.during = func(run string) {
		if run == "make web" {
			c.write("web/generated", "1")
		}
	}
	first := c.check(stepStream)
	c.wantRan(first, false, everyCommand...)
	if first.Relied != nil || len(first.Changed) != 1 || first.Changed[0].Repo != "web" ||
		!slices.Equal(first.Changed[0].Paths, []string{"generated"}) {
		t.Errorf("relied %v, changed %+v", first.Relied, first.Changed)
	}
	// Every command that exited 0 has failed, the one in app too (GATE-2).
	want := []api.Outcome{api.OutcomeFailed, api.OutcomeFailed, api.OutcomeFailed}
	if !slices.Equal(outcomesOf(first), want) || *first.Runs[0].Exit != 0 {
		t.Errorf("runs %+v", first.Runs)
	}
	c.during = nil
	c.wantRan(c.check(stepStream), true, everyCommand...)
}

// With one command run and two reused, a change during the run fails the close,
// and records no failure of the reused ones (GATE-2).
func TestAChangeWhileOneCommandRunsEndsTheReusedPasses(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.codes["make web"] = 1
	c.check(stepStream)
	c.codes["make web"] = 0
	c.during = func(string) { c.write("app/generated", "1") }
	result := c.check(stepStream)
	c.wantRan(result, false, "make web")
	want := []api.Outcome{api.OutcomeReused, api.OutcomeFailed, api.OutcomeReused}
	if !slices.Equal(outcomesOf(result), want) || len(result.Rows) != 1 || result.Relied != nil {
		t.Errorf("outcomes %v, rows %+v, relied %v", outcomesOf(result), result.Rows, result.Relied)
	}
}

func TestOnlyWhatDidNotPassRunsAgain(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.codes["make web"] = 1
	first := c.check(stepStream)
	c.wantRan(first, false, everyCommand...)
	if len(first.Rows) != 3 || first.Relied != nil {
		t.Errorf("rows %+v", first.Rows)
	}
	c.codes["make web"] = 0
	second := c.check(stepStream)
	c.wantRan(second, true, "make web")
	want := []api.Outcome{api.OutcomeReused, api.OutcomePassed, api.OutcomeReused}
	if !slices.Equal(outcomesOf(second), want) || len(second.Relied) != 3 || second.Relied[1].Reused {
		t.Errorf("outcomes %v, relied %+v", outcomesOf(second), second.Relied)
	}
}

func TestALaterFailureEndsAReuse(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.check(stepStream)
	c.codes["make web"] = 1
	// ratchet gate uses no earlier pass (GATE-7).
	c.wantRan(c.gate(stepStream), false, everyCommand...)
	c.codes["make web"] = 0
	c.wantRan(c.check(stepStream), true, "make web")
}

func TestAPassOfAnotherStepIsReused(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	first := c.check(stepStream)
	second := c.check(stepShip)
	c.wantRan(second, true)
	if len(second.Relied) != 1 || !second.Relied[0].Reused || second.Relied[0].Step != first.Rows[0].Step ||
		second.Relied[0].Step == plan.Parse([]byte(c.content)).Steps()[stepShip].ID {
		t.Errorf("relied %+v", second.Relied)
	}
	// The other way round, the pass of the second step has no fingerprint of web,
	// which the gate of the first runs in too.
	other, _ := newCheckout(t, "plan.md")
	other.wantRan(other.check(stepShip), true, "make check")
	other.wantRan(other.check(stepStream), true, everyCommand...)
}

// The plan is left out of the fingerprint, so writing a pass into a plan inside
// a repository does not end it (GATE-8).
func TestAPassHoldsAfterItsRowsAreWrittenIntoTheRepository(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "app/plan.md")
	c.wantRan(c.check(stepStream), true, everyCommand...)
	c.wantRan(c.check(stepStream), true)
	c.wantRan(c.check(stepStream), true)
}

func TestWithoutAFingerprintEveryCommandRuns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		git  func(fake *gitfake.Fake) (git.Git, error)
	}{
		{
			name: "of one repository",
			git:  func(fake *gitfake.Fake) (git.Git, error) { return fake, nil },
		},
		{
			name: "with no git",
			git:  func(*gitfake.Fake) (git.Git, error) { return nil, errors.New("no git") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, fake := newCheckout(t, "plan.md")
			// A merge that is under way leaves web with no fingerprint.
			fake.Unmerge(c.path("web"), "main")
			c.engine.Git = func() (git.Git, error) { return tt.git(fake) }
			first := c.check(stepStream)
			c.wantRan(first, true, everyCommand...)
			if tree, found := first.Rows[0].Before["web"]; !found || tree != nil || first.Unfingerprinted["web"] == "" {
				t.Errorf("before %v, reasons %v", first.Rows[0].Before, first.Unfingerprinted)
			}
			c.wantRan(c.check(stepStream), true, everyCommand...)
		})
	}
}

// A row that cannot be read can be a failure, so no pass above it is taken as
// the latest word.
func TestAPlanWithABadRowIsRefused(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.check(stepStream)
	content := record(t, c.content, c.rows...)
	content = content[:strings.LastIndex(content, "```")] + `{"event":"gate","exit":1}` + "\n```\n"
	parsed := plan.Parse([]byte(content))
	q := c.request(stepStream)
	q.Plan, q.Step, c.ran = parsed, parsed.Steps()[stepStream], nil
	_, err := c.engine.CheckGate(t.Context(), q)
	var unreadable *status.Unreadable
	if !errors.As(err, &unreadable) || len(c.ran) > 0 {
		t.Errorf("error %v, ran %q", err, c.ran)
	}
}

func TestACancel(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.ran = nil
	if _, err := c.engine.CheckGate(ctx, c.request(stepStream)); !errors.Is(err, context.Canceled) || len(c.ran) > 0 {
		t.Errorf("before the fingerprints: %v, ran %q", err, c.ran)
	}

	// A command that had ended has its row, with the fingerprints after it. The
	// cancel is made while the last directory's command runs.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan struct{}, 3)
	q := c.request(stepStream)
	q.Done = func(int, gate.Result) { ended <- struct{}{} }
	c.during = func(run string) {
		if run == "make web" {
			<-ended
			<-ended
			cancel()
		}
	}
	q.Starter = canceling{checkout: c}
	result := c.send(ctx, q)
	if !result.Canceled || result.Passed || result.Relied != nil || len(result.Rows) != 2 {
		t.Fatalf("canceled %t, rows %+v", result.Canceled, result.Rows)
	}
	for _, row := range result.Rows {
		if row.Run == "make web" || row.After["app"] == nil || *row.After["app"] != *row.Before["app"] {
			t.Errorf("row %+v", row)
		}
	}
}

// A cancel that arrives when the last command has already exited 0 still ends
// the gate without a pass.
func TestACancelAfterTheLastCommand(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.during = func(string) { cancel() }
	result := c.send(ctx, c.request(stepShip))
	if !result.Canceled || result.Passed || result.Relied != nil || len(result.Rows) != 1 {
		t.Errorf("canceled %t, passed %t, rows %+v", result.Canceled, result.Passed, result.Rows)
	}
}

// With no command that ran to its end there is no row, so no fingerprint is
// taken after the cancel.
func TestACancelBeforeAnyCommandEnds(t *testing.T) {
	t.Parallel()

	c, fake := newCheckout(t, "plan.md")
	var timeouts []time.Duration
	c.engine.Git = func() (git.Git, error) { return optionsOf{Git: fake, timeouts: &timeouts}, nil }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := c.request(stepShip)
	q.Starter = starter(func() (proc.Result, error) {
		cancel()
		return proc.Result{End: proc.EndCanceled}, nil
	})
	result := c.send(ctx, q)
	if !result.Canceled || result.Passed || len(result.Rows) != 0 || len(timeouts) != 1 {
		t.Errorf("rows %+v, %d fingerprints", result.Rows, len(timeouts))
	}
}

// optionsOf records the timeout that each fingerprint is taken with.
type optionsOf struct {
	git.Git
	timeouts *[]time.Duration
}

func (o optionsOf) Fingerprint(ctx context.Context, root string, f git.FingerprintOptions) (string, error) {
	*o.timeouts = append(*o.timeouts, f.Timeout)
	return o.Git.Fingerprint(ctx, root, f)
}

// The fingerprint of a repository has the repository's timeout, and the gate
// gets the plan's proof folder, the log and the output of the request.
func TestWhatAGateIsGiven(t *testing.T) {
	t.Parallel()

	c, fake := newCheckout(t, "app/plan.md")
	c.write("app/ratchet.json", `{"version": 1, "repository": {"timeout": "7m"}}`)
	var timeouts []time.Duration
	c.engine.Git = func() (git.Git, error) { return optionsOf{Git: fake, timeouts: &timeouts}, nil }
	var set []string
	var lines []gate.Line
	q := c.request(stepShip)
	q.Starter = writing(func(p gate.Process) { set = p.Set })
	q.Log = &gate.Log{Folder: t.TempDir(), PlanID: q.Plan.ID, StepID: q.Step.ID}
	q.Output = func(l gate.Line) { lines = append(lines, l) }
	result := c.send(t.Context(), q)
	if !slices.Equal(timeouts, []time.Duration{7 * time.Minute, 7 * time.Minute}) {
		t.Errorf("timeouts %v", timeouts)
	}
	if !slices.Contains(set, "RATCHET_PROOFS="+c.path("app/proofs")) {
		t.Errorf("variables %q", set)
	}
	if len(result.Runs) != 1 || result.Runs[0].Log == "" || len(lines) == 0 {
		t.Errorf("runs %+v, lines %v", result.Runs, lines)
	}
}

// writing is a command that writes a line and exits 0.
type writing func(p gate.Process)

func (w writing) Run(_ context.Context, p gate.Process) (proc.Result, error) {
	w(p)
	_, err := p.Stdout.Write([]byte("done\n"))
	return proc.Result{End: proc.EndExited}, err
}

// canceling reports a command whose context ended as canceled.
type canceling struct {
	*checkout
}

func (c canceling) Run(ctx context.Context, p gate.Process) (proc.Result, error) {
	result, err := c.checkout.Run(ctx, p)
	if p.Command == "make web" && ctx.Err() != nil {
		return proc.Result{End: proc.EndCanceled}, err
	}
	return result, err
}

// A row records how its command ended (STA-2).
func TestTheRowOfACommandThatDidNotExit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		end   proc.End
		ended plan.Ended
	}{
		{
			name:  "timed out",
			end:   proc.EndTimedOut,
			ended: plan.EndedTimedOut,
		},
		{
			name:  "killed",
			end:   proc.EndSignaled,
			ended: plan.EndedKilled,
		},
		{
			name:  "not started",
			end:   0,
			ended: plan.EndedNotStarted,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := newCheckout(t, "plan.md")
			q := c.request(stepShip)
			q.Via = "boss"
			q.Starter = starter(func() (proc.Result, error) { return proc.Result{End: tt.end}, nil })
			result := c.send(t.Context(), q)
			if result.Passed || len(result.Rows) != 1 {
				t.Fatalf("%+v", result)
			}
			row := result.Rows[0]
			if row.Exit != nil || row.Ended != tt.ended || row.Via != "boss" || row.By != plan.RoleRatchet ||
				row.Event != plan.EventGate || row.Title != "Ship" || row.Millis < 0 {
				t.Errorf("row %+v", row)
			}
			if _, err := row.Encode(); err != nil {
				t.Error(err)
			}
		})
	}
}

type starter func() (proc.Result, error)

func (s starter) Run(context.Context, gate.Process) (proc.Result, error) { return s() }

// Rows that another process wrote while the gate ran are read again before the
// close, by the same rule.
func TestAPassIsCheckedAgainAgainstLaterRows(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.codes["make web"] = 1
	c.check(stepStream)
	c.codes["make web"] = 0
	result := c.check(stepStream)
	before := c.rows[:len(c.rows)-len(result.Rows)]

	still, ok := result.Still(before)
	if !ok || !slices.Equal(still, result.Relied) {
		t.Errorf("unchanged rows: %t %+v", ok, still)
	}

	later := before[0]
	later.At = later.At.Add(1e9)
	still, ok = result.Still(append(slices.Clone(before), later))
	if !ok || !still[0].At.Equal(later.At) || !still[0].Reused {
		t.Errorf("a later pass: %t %+v", ok, still)
	}
	// The result and the close row name one run.
	if at := later.At.UTC().Format("2006-01-02T15:04:05Z"); result.Runs[0].At != at || !result.Relied[0].At.Equal(later.At) {
		t.Errorf("run at %s and relied %+v, want %s", result.Runs[0].At, result.Relied[0], at)
	}

	one := 1
	failed := before[0]
	failed.Exit = &one
	if still, ok := result.Still(append(slices.Clone(before), failed)); ok || still != nil {
		t.Errorf("a later failure of a reused command: %+v", still)
	}
	// The command that ran has its own row after those of others.
	ran := result.Rows[0]
	ran.Exit = &one
	if _, ok := result.Still(append(slices.Clone(before), ran)); !ok {
		t.Error("a failure of the command that ran ends nothing")
	}
}

func TestAGateWithNoCommandAsksGitNothing(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{"a.md": text("1", "", acked)})
	parsed := plan.Parse([]byte(text("1", "", acked)))
	e := engine.Engine{Git: func() (git.Git, error) {
		t.Error("git was asked for")
		return nil, errors.New("no git")
	}}
	result, err := e.CheckGate(t.Context(), engine.GateRequest{
		Plan: parsed, Step: parsed.Steps()[0], File: filepath.Join(q.Dir, "a.md"), Reuse: true,
	})
	if err != nil || !result.Passed || len(result.Runs) != 0 || len(result.Relied) != 0 || len(result.Trees) != 0 {
		t.Errorf("%+v %v", result, err)
	}
}

// A Starter can say that a command was canceled though the caller's context
// goes on. That command proved nothing.
func TestACommandTheStarterCanceledIsNoPass(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	q := c.request(stepShip)
	q.Starter = starter(func() (proc.Result, error) { return proc.Result{End: proc.EndCanceled}, nil })
	result := c.send(t.Context(), q)
	if !result.Canceled || result.Passed || result.Relied != nil || len(result.Rows) != 0 {
		t.Errorf("canceled %t, passed %t, rows %+v", result.Canceled, result.Passed, result.Rows)
	}
}

// cancelsAtSecond cancels while the second fingerprint is taken.
type cancelsAtSecond struct {
	git.Git
	calls  *int
	cancel context.CancelFunc
}

func (g cancelsAtSecond) Fingerprint(ctx context.Context, root string, f git.FingerprintOptions) (string, error) {
	if *g.calls++; *g.calls == 2 {
		g.cancel()
	}
	return g.Git.Fingerprint(ctx, root, f)
}

func TestACancelDuringTheSecondFingerprint(t *testing.T) {
	t.Parallel()

	c, fake := newCheckout(t, "plan.md")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	c.engine.Git = func() (git.Git, error) { return cancelsAtSecond{Git: fake, calls: &calls, cancel: cancel}, nil }
	result := c.send(ctx, c.request(stepShip))
	if !result.Canceled || result.Passed || result.Relied != nil || len(result.Rows) != 1 || result.Rows[0].After["app"] == nil {
		t.Errorf("canceled %t, passed %t, rows %+v", result.Canceled, result.Passed, result.Rows)
	}
}

// Another gate records a failure of a command while this one runs it, and this
// one passes. Its row goes below the failure, and the pass is not reused.
func TestAFailureRecordedWhileTheGateRanEndsItsPass(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	var failed plan.Row
	c.during = func(string) {
		one := 1
		failed = plan.Row{
			At: time.Now().UTC().Add(time.Second).Truncate(time.Second), Event: plan.EventGate,
			Step: stepID(c.content, stepShip), Run: "make check", Repo: "app", Dir: ".", Exit: &one,
		}
	}
	q := c.request(stepShip)
	result, err := c.engine.CheckGate(t.Context(), q)
	if err != nil || !result.Passed || len(result.Rows) != 1 {
		t.Fatal(result, err)
	}
	c.rows = append(c.rows, failed, result.Rows[0])
	c.during = nil
	c.wantRan(c.check(stepShip), true, "make check")
}

func TestAReasonGoesWithItsFingerprint(t *testing.T) {
	t.Parallel()

	c, fake := newCheckout(t, "plan.md")
	calls := 0
	c.engine.Git = func() (git.Git, error) { return failsFirst{Git: fake, calls: &calls}, nil }
	result := c.check(stepShip)
	if result.Trees["app"] == nil || len(result.Unfingerprinted) != 0 {
		t.Errorf("trees %v, reasons %v", result.Trees, result.Unfingerprinted)
	}
}

// failsFirst fails the first fingerprint.
type failsFirst struct {
	git.Git
	calls *int
}

func (g failsFirst) Fingerprint(ctx context.Context, root string, f git.FingerprintOptions) (string, error) {
	if *g.calls++; *g.calls == 1 {
		return "", errors.New("busy")
	}
	return g.Git.Fingerprint(ctx, root, f)
}

// stuck is a git whose fingerprints after the first of each repository, and
// whose lists of paths, do not return before their context ends.
type stuck struct {
	git.Git
	mu    *sync.Mutex
	taken map[string]bool
	// slow says which repositories are stuck.
	slow  []string
	begin func()
}

func (g stuck) Fingerprint(ctx context.Context, root string, f git.FingerprintOptions) (string, error) {
	g.mu.Lock()
	again := g.taken[root]
	g.taken[root] = true
	g.mu.Unlock()
	if again && slices.Contains(g.slow, filepath.Base(root)) {
		g.begin()
		<-ctx.Done()
		return "", ctx.Err()
	}
	return g.Git.Fingerprint(ctx, root, f)
}

func (g stuck) ChangedPaths(ctx context.Context, _, _, _ string) ([]git.Change, error) {
	g.begin()
	<-ctx.Done()
	return nil, ctx.Err()
}

// After a cancel git gets a short time of its own, each repository all of it,
// and what it does not answer in that time is null.
func TestACancelLimitsTheWaitForGit(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	tests := []struct {
		name string
		slow []string
		// duringCommand cancels before the second fingerprint starts, and
		// otherwise the cancel arrives while git is busy.
		duringCommand bool
		missing       []string
		// failed is a command that exits 1, and rows are the commands that have a
		// row.
		failed string
		rows   []string
	}{
		{
			name:          "before the fingerprint",
			slow:          []string{"app"},
			duringCommand: true,
			missing:       []string{"app"},
		},
		{
			name:    "during the fingerprint",
			slow:    []string{"app"},
			missing: []string{"app"},
		},
		{
			name:    "a command that failed",
			slow:    []string{"app"},
			missing: []string{"app"},
			failed:  "make check",
			rows:    []string{"make check"},
		},
		{
			name: "while the paths are listed",
			rows: []string{"make check", "make web", "make docs"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, fake := newCheckout(t, "plan.md")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			begin := cancel
			if tt.duringCommand {
				begin = func() {}
			}
			c.engine.CancelLimit = 2 * time.Second
			c.engine.Git = func() (git.Git, error) {
				return stuck{Git: fake, mu: &sync.Mutex{}, taken: map[string]bool{}, slow: tt.slow, begin: begin}, nil
			}
			if tt.failed != "" {
				c.codes[tt.failed] = 1
			}
			c.during = func(run string) {
				if tt.slow == nil && run == "make check" {
					c.write("app/generated", "1")
				}
				if tt.duringCommand && run == "make web" {
					cancel()
				}
			}
			q := c.request(stepStream)
			done := make(chan *engine.GateCheck, 1)
			go func() {
				result, err := c.engine.CheckGate(ctx, q)
				if err != nil {
					t.Error(err)
				}
				done <- result
			}()
			var result *engine.GateCheck
			select {
			case result = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("still waiting for git")
			}
			if result == nil || result.Passed || !result.Canceled {
				t.Fatalf("%+v", result)
			}
			var rows []string
			for _, row := range result.Rows {
				rows = append(rows, row.Run)
				for _, repo := range []string{"app", "web"} {
					tree, found := row.After[repo]
					if !found || (tree == nil) != slices.Contains(tt.missing, repo) {
						t.Errorf("after %v, of %s %v", row.After, repo, tree)
					}
				}
			}
			if !slices.Equal(rows, tt.rows) {
				t.Errorf("rows of %q, want %q", rows, tt.rows)
			}
			// A command that exited 0 and has no row is shown as canceled.
			for _, run := range result.Runs {
				canceled := !slices.Contains(tt.rows, run.Command) && run.Command != tt.failed
				if canceled != (run.Outcome == api.OutcomeCanceled) {
					t.Errorf("%s is %s", run.Command, run.Outcome)
				}
			}
			// A repository that git was stopped on is not one that changed.
			if len(tt.missing) > 0 && len(result.Changed) != 0 {
				t.Errorf("changed %+v", result.Changed)
			}
		})
	}
}

func TestStillIsFalseForAGateThatDidNotPass(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	c.codes["make check"] = 1
	result := c.check(stepShip)
	if relied, ok := result.Still(nil); ok || relied != nil {
		t.Errorf("%t %+v", ok, relied)
	}
}

// A repository that was fingerprinted and has changed fails a command that
// exited 0, though git was stopped before it had read another.
func TestAChangeSeenAfterACancelFails(t *testing.T) {
	t.Parallel()

	c, fake := newCheckout(t, "plan.md")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.engine.CancelLimit = 500 * time.Millisecond
	c.engine.Git = func() (git.Git, error) {
		return stuck{Git: fake, mu: &sync.Mutex{}, taken: map[string]bool{}, slow: []string{"app"}, begin: cancel}, nil
	}
	c.during = func(run string) {
		if run == "make web" {
			c.write("web/generated", "1")
		}
	}
	result := c.send(ctx, c.request(stepStream))
	if len(result.Rows) != 3 || len(result.Changed) != 1 || result.Changed[0].Repo != "web" {
		t.Errorf("rows %+v, changed %+v", result.Rows, result.Changed)
	}
}

// With commands that started and none that ran to an end, no fingerprint was
// taken after them.
func TestNoTreesWithoutACommandThatEnded(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	q := c.request(stepShip)
	q.Starter = starter(func() (proc.Result, error) { return proc.Result{End: proc.EndCanceled}, nil })
	if result := c.send(t.Context(), q); result.Trees != nil {
		t.Errorf("trees %v", result.Trees)
	}
}

// A fingerprint holds no empty folder, so the folder of a command can be gone
// while the files are the same. The command then runs, and fails (DIS-6).
func TestAPassIsNotReusedWithoutItsFolder(t *testing.T) {
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	if err := os.Remove(c.path("app/docs/index")); err != nil {
		t.Fatal(err)
	}
	c.check(stepStream)
	c.wantRan(c.check(stepStream), true)
	if err := os.Remove(c.path("app/docs")); err != nil {
		t.Fatal(err)
	}
	result := c.check(stepStream)
	want := []api.Outcome{api.OutcomeReused, api.OutcomeReused, api.OutcomeFailed}
	if result.Passed || !slices.Equal(outcomesOf(result), want) {
		t.Errorf("passed %t, outcomes %v", result.Passed, outcomesOf(result))
	}
}

// A row's time is when its command ended, and "ms" is how long it took, which
// together give when it started (GATE-7).
func TestTheTimesOfARow(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c, _ := newCheckout(t, "plan.md")
	const took = 1100 * time.Millisecond
	var ending time.Time
	q := c.request(stepShip)
	q.Starter = starter(func() (proc.Result, error) {
		time.Sleep(took)
		ending = time.Now().UTC()
		return proc.Result{End: proc.EndExited}, nil
	})
	result := c.send(t.Context(), q)
	row := result.Rows[0]
	if row.At.Before(ending.Truncate(time.Second)) || row.At.After(time.Now()) || row.Millis < took.Milliseconds() {
		t.Errorf("at %v and %d ms for a command that ended after %v", row.At, row.Millis, ending)
	}
}
