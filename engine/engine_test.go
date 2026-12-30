package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// folder writes each plan into a new folder, and returns the request for it.
func folder(t *testing.T, plans map[string]string) scope.Request {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range plans {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return scope.Request{Dir: dir, Folder: "."}
}

func text(digit, front, body string) string {
	return "---\nratchet: 1\nplan: p-" + strings.Repeat(digit, 8) + "\n" + front + "---\n\n" + body
}

func at(n int) time.Time { return time.Date(2026, 3, 1, 10, n, 0, 0, time.UTC) }

// stepID returns the ID of the nth step.
func stepID(content string, n int) string { return plan.Parse([]byte(content)).Steps()[n].ID }

// record appends rows that are given their step's title by its index, or keep
// their own ID.
func record(t *testing.T, content string, rows ...plan.Row) string {
	t.Helper()
	steps := plan.Parse([]byte(content)).Steps()
	lines := []string{content, "## Record", "", "```ratchet-record"}
	for _, row := range rows {
		if row.By == "" {
			row.By = plan.RoleRatchet
		}
		for _, s := range steps {
			if row.Step == s.ID {
				row.Title = s.Title
			}
		}
		line, err := row.Encode()
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	return strings.Join(append(lines, "```", ""), "\n")
}

func detail(t *testing.T, e engine.Engine, q scope.Request, name string) *engine.Detail {
	t.Helper()
	d, err := e.Detail(q, name)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const acked = "# A\n\n## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] Do\n"

// A view asks git nothing (STA-12).
func TestNoViewAsksForGit(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-12/1")

	q := folder(t, map[string]string{"a.md": text("1", "", acked)})
	e := engine.Engine{
		Git: func() (git.Git, error) {
			t.Error("git was asked for")
			return nil, errors.New("no git")
		},
	}
	if _, err := e.Overview(q, engine.Filter{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Log(q, "a.md"); err != nil {
		t.Fatal(err)
	}
	detail(t, e, q, "a.md")
}

func TestAPlanThatARunHolds(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{"a.md": text("1", "", acked)})
	pid := 7
	var asked []string
	held := engine.Engine{
		Run: func(file string) (*api.Run, error) {
			asked = append(asked, file)
			return &api.Run{PID: &pid, Started: "2026-03-01T10:00:00Z"}, nil
		},
	}
	d := detail(t, held, q, "a")
	if d.Run == nil || *d.Run.PID != 7 || d.Steps[0].Acks != nil || !slices.Equal(asked, []string{filepath.Join(q.Dir, "a.md")}) {
		t.Errorf("got the run %+v, the acks %+v, asked of %q", d.Run, d.Steps[0].Acks, asked)
	}
	if !slices.ContainsFunc(d.Flags, func(f status.Flag) bool { return f.Kind == status.FlagKindRunInProgress }) {
		t.Errorf("got the flags %+v", d.Flags)
	}
	// Without one, the acks are there, empty or not.
	if d = detail(t, engine.Engine{}, q, "a"); d.Run != nil || len(d.Steps[0].Acks) != 1 {
		t.Errorf("got %+v, %+v", d.Run, d.Steps[0].Acks)
	}
}

// A lock that cannot be tested is one warning, however many plans there are.
func TestARunLockThatCannotBeTested(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{"a.md": text("1", "", acked), "b.md": text("2", "", acked)})
	broken := engine.Engine{Run: func(string) (*api.Run, error) { return nil, errors.New("no state folder") }}
	o, err := broken.Overview(q, engine.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"cannot tell whether a run holds a plan: no state folder"}
	if !slices.Equal(o.Notices, want) || o.Plans[0].Run != nil {
		t.Errorf("got %q and %+v", o.Notices, o.Plans[0].Run)
	}
}

func TestTheSummaryOfAPlan(t *testing.T) {
	t.Parallel()

	ahead := text("1", "depends_on: [p-22222222, p-33333333]\n", "# Ahead\n\n## One\n\n- [ ] a\n\n## Two\n\n- [/] b\n")
	ahead = record(t, ahead, plan.Row{
		At: at(1), Event: plan.EventOutOfOrder, By: plan.RoleUser, Step: stepID(ahead, 1), Todo: "t-000000",
		Steps: []string{stepID(ahead, 0)}, Plans: []string{},
	})
	q := folder(t, map[string]string{
		"ahead.md": ahead,
		// One dependency has no title, and one cannot be read.
		"untitled.md": text("2", "", "## One\n\n- [ ] a\n"),
		"broken.md":   text("3", "", "# Broken\n\n## Record\n\n```ratchet-record\nnot a row\n```\n"),
		"twin-a.md":   text("4", "", "# Twin\n"),
		"twin-b.md":   text("4", "", "# Twin\n"),
	})
	o, err := engine.Engine{}.Overview(q, engine.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	plans := map[string]api.PlanSummary{}
	for _, p := range o.Plans {
		plans[p.Path] = p
	}
	facts := plans["ahead.md"].PlanFacts
	if facts.StartedAhead != 1 || len(facts.WaitingOn) != 2 {
		t.Fatalf("got %+v", facts)
	}
	if first := facts.WaitingOn[0]; first.Title == nil || *first.Title != "untitled.md" {
		t.Errorf("got %+v", first)
	}
	// Why a plan that is not parked is not met is not a park's reason.
	if second := facts.WaitingOn[1]; second.ParkedReason != "" {
		t.Errorf("got %+v", second)
	}
	for _, name := range []string{"twin-a.md", "twin-b.md"} {
		if e := plans[name].Error; e == nil || e.Code != api.CodeDuplicatePlanID {
			t.Errorf("%s: got %+v", name, e)
		}
	}
}

func TestAFilterKeepsWhatCannotBeLeftOut(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{
		"block.md": text("1", "", "# Block\n\n## Step\n\n```ratchet\nbogus: 1\n```\n\n- [ ] a\n"),
		"doing.md": text("2", "", "# Doing\n\n## Step\n\n- [/] a\n"),
		"other.md": text("3", "", "# Other\n\n## Step\n\n- [ ] a\n"),
	})
	o, err := engine.Engine{}.Overview(q, engine.Filter{Group: "none"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range o.Plans {
		names = append(names, p.Path)
	}
	if !slices.Equal(names, []string{"block.md", "doing.md"}) || o.Hidden.Filtered != 1 {
		t.Errorf("got %q, %+v", names, o.Hidden)
	}
}

func TestWhoWaitsOnAPlan(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{
		// A plan's dependency on itself does not list it.
		"a.md": text("1", "depends_on: [p-11111111, p-22222222]\n", "# A\n\n## S\n\n- [ ] a\n"),
		"b.md": text("2", "depends_on: [p-11111111]\n", "# B\n\n## S\n\n- [ ] a\n"),
	})
	d := detail(t, engine.Engine{}, q, "a")
	if !slices.Equal(d.WaitedOnBy, []api.PlanName{{
		ID:    "p-22222222",
		Title: "B",
	}}) {
		t.Errorf("got %+v", d.WaitedOnBy)
	}
	// Under --plan the others are read for the dependencies, and are not in the
	// scope.
	q.Folder, q.Plan = "", "a.md"
	o, err := engine.Engine{}.Overview(q, engine.Filter{})
	if err != nil || len(o.Plans) != 1 {
		t.Errorf("got %+v, %v", o, err)
	}
	if d = detail(t, engine.Engine{}, q, "a"); len(d.WaitedOnBy) != 0 {
		t.Errorf("got %+v", d.WaitedOnBy)
	}
}

func TestTheTimeOfTheReadyRow(t *testing.T) {
	t.Parallel()

	body := text("1", "", "# A\n\n## S\n\n- [ ] a\n")
	hashes, err := status.Hash(plan.Parse([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	ready := plan.Row{At: at(5), Event: plan.EventReady, By: plan.RoleUser, Contract: hashes.Contract, Text: hashes.Text}
	edited := strings.Replace(record(t, body, ready), "# A\n", "# A\n\nMore.\n", 1)
	d := detail(t, engine.Engine{}, folder(t, map[string]string{"a.md": edited}), "a")
	if d.Approval != "edited since ready" || d.ReadyAt != "2026-03-01T10:05:00Z" {
		t.Errorf("got %q at %q", d.Approval, d.ReadyAt)
	}
}

func TestEachSkippedTodoHasItsOwnReason(t *testing.T) {
	t.Parallel()

	body := text("1", "", "# A\n\n## S\n\n- [-] a\n- [-] b\n")
	todos := plan.Parse([]byte(body)).Steps()[0].Todos
	var rows []plan.Row
	for _, todo := range todos {
		rows = append(rows, plan.Row{
			At: at(1), Event: plan.EventSkip, By: plan.RoleUser, Step: stepID(body, 0), Todo: todo.ID, Text: todo.Text,
			Reason: "no " + todo.Text,
		})
	}
	d := detail(t, engine.Engine{}, folder(t, map[string]string{"a.md": record(t, body, rows...)}), "a")
	if got := d.Steps[0].Todos; got[0].Reason != "no a" || got[1].Reason != "no b" {
		t.Errorf("got %+v", got)
	}
}

func TestTheLatestResultOfAGate(t *testing.T) {
	t.Parallel()

	body := text("1", "repos: [app]\ngates: [make]\n", "# A\n\n## One\n\n- [x] a\n\n## Two\n\n- [x] b\n\n## Three\n\n- [x] c\n")
	one, two, three := stepID(body, 0), stepID(body, 1), stepID(body, 2)
	tree := "t"
	trees := map[string]*string{"app": &tree}
	zero, bad := 0, 1
	gate := func(minute int, step string, exit *int) plan.Row {
		row := plan.Row{
			At: at(minute), Event: plan.EventGate, Step: step, Run: "make", Repo: "app", Dir: ".", Exit: exit,
			Before: trees, After: trees, Millis: int64(minute) * 1000,
		}
		if exit == nil {
			row.Ended = plan.EndedTimedOut
		}
		if step == two {
			row.Millis = 9000
		}
		return row
	}
	closing := func(minute int, step, from string, relied int) plan.Row {
		return plan.Row{
			At: at(minute), Event: plan.EventClose, Step: step, Trees: trees, Acks: []string{},
			Relied: []plan.Relied{{
				Run:    "make",
				Repo:   "app",
				Dir:    ".",
				Step:   from,
				At:     at(relied),
				Reused: true,
			}},
		}
	}
	latest := func(rows ...plan.Row) *engine.Detail {
		t.Helper()
		return detail(t, engine.Engine{}, folder(t, map[string]string{"a.md": record(t, body, rows...)}), "a")
	}
	show := func(d *engine.Detail, step int) string {
		g := d.Steps[step].Gates[0]
		if g.Latest == nil {
			return "none"
		}
		return string(g.Latest.Outcome) + " " + g.Latest.At + " " + map[bool]string{true: "reused", false: ""}[g.Reused]
	}

	// Rows of two steps at one time: the pass is the one of the step named.
	d := latest(gate(1, one, &zero), gate(1, two, &bad), closing(2, three, one, 1))
	if got := show(d, 2); got != "reused 2026-03-01T10:01:00Z reused" {
		t.Errorf("got %q", got)
	}
	own := closing(2, three, one, 1)
	own.Relied[0].Reused = false
	d = latest(gate(1, one, &zero), gate(1, two, &zero), own)
	// Both steps passed at that time, and the named one's run took its time.
	if got := d.Steps[2].Gates[0].Latest; got == nil || got.Seconds != 1 || got.Outcome != api.OutcomePassed {
		t.Errorf("got %+v", got)
	}
	// A close that names a failure shows no pass.
	d = latest(gate(1, one, &bad), closing(2, three, one, 1))
	if got := show(d, 2); got != "none" {
		t.Errorf("a close that is not backed: got %q", got)
	}
	// A run after the close is the latest, and the close still reused one.
	d = latest(gate(1, one, &zero), closing(2, three, one, 1), gate(3, three, &bad))
	if got := show(d, 2); got != "failed 2026-03-01T10:03:00Z reused" {
		t.Errorf("got %q", got)
	}
	d = latest(gate(4, one, nil))
	if got := show(d, 0); got != "timed-out 2026-03-01T10:04:00Z " {
		t.Errorf("got %q", got)
	}
}

func TestTheStepTitleOfARow(t *testing.T) {
	t.Parallel()

	body := text("1", "", "# A\n\n## New title\n\n- [ ] a\n")
	content := record(t, body, plan.Row{At: at(1), Event: plan.EventBlock, By: plan.RoleUser, Step: stepID(body, 0), Reason: "r"})
	content = strings.Replace(content, `"title":"New title"`, `"title":"Old title"`, 1)
	log, err := engine.Engine{}.Log(folder(t, map[string]string{"a.md": content}), "a")
	if err != nil {
		t.Fatal(err)
	}
	if row := log.Rows[0]; row.StepTitle != "New title" || row.Title != "Old title" {
		t.Errorf("got %q, %q", row.StepTitle, row.Title)
	}
}

func TestAPlanWithManyProblems(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{
		"a.md": text("1", "", "# A\n\n## Record\n\n```ratchet-record\n"+strings.Repeat("not a row\n", 200)+"```\n"),
	})
	o, err := engine.Engine{}.Overview(q, engine.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	message := o.Plans[0].Error.Message
	if got := strings.Count(message, "not valid JSON"); got != 4 || !strings.HasSuffix(message, " (and 196 more in this file)") {
		t.Errorf("got %d of them: %s", got, message)
	}
}
