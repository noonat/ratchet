package engine_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// Everything one command changes in a plan is one write (CON-4).
func TestOneWriteForEachPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-4/2")

	one := text("1", "", "# A\n\n## Step\n\n- [/] a\n- [/] b\n- [/] c\n")
	two := text("2", "", "# B\n\n## Step\n\n- [/] d\n")
	q := folder(t, map[string]string{"one.md": one, "two.md": two})
	var ids []string
	for _, content := range []string{one, two} {
		for _, todo := range plan.Parse([]byte(content)).Steps()[0].Todos {
			ids = append(ids, todo.ID)
		}
	}
	for _, c := range []struct {
		ids    []string
		writes int
	}{{
		ids:    ids[:3],
		writes: 1,
	}, {
		ids:    ids,
		writes: 1,
	}} {
		// The second command has nothing to write in the first plan.
		writes := 0
		e := engine.WithWriter(engine.Engine{}, files.Writer{
			Hook: func(s files.Step) {
				if s == files.StepRenamed {
					writes++
				}
			},
		})
		got, err := e.ChangeTodos(context.Background(), q, engine.TodoChange{Verb: engine.VerbDone, IDs: c.ids})
		if err != nil {
			t.Fatal(err)
		}
		for _, result := range got.Results.Results {
			if !result.OK {
				t.Errorf("got %+v %+v", result, result.Error)
			}
		}
		if writes != c.writes {
			t.Errorf("%d IDs made %d writes, want %d", len(c.ids), writes, c.writes)
		}
	}
}

// While a run holds a plan, a refusal names no ack (RUN-2).
func TestNoAckIsNamedWhileARunHoldsThePlan(t *testing.T) {
	t.Parallel()

	body := text("1", "", "# A\n\n## One\n\n```ratchet\nacks: [looked]\n```\n\n- [x] a\n\n## Two\n\n- [ ] z\n")
	first := plan.Parse([]byte(body)).Steps()[0]
	row, err := (plan.Row{
		At: at(0), Event: plan.EventChecked, By: plan.RoleRatchet, Step: first.ID, Title: first.Title,
		Relied: []plan.Relied{}, Trees: map[string]*string{},
	}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	q := folder(t, map[string]string{"a.md": body + "\n## Record\n\n```ratchet-record\n" + row + "\n```\n"})
	change := engine.TodoChange{
		Verb: engine.VerbStart, IDs: []string{plan.Parse([]byte(body)).Steps()[1].Todos[0].ID},
	}
	for _, c := range []struct {
		run   func(string) (*api.Run, error)
		names bool
	}{
		{
			run:   nil,
			names: true,
		},
		{
			run:   func(string) (*api.Run, error) { return nil, nil },
			names: true,
		},
		{
			run:   func(string) (*api.Run, error) { return &api.Run{}, nil },
			names: false,
		},
		{
			run:   func(string) (*api.Run, error) { return nil, errors.New("cannot tell") },
			names: false,
		},
	} {
		var run func(string) (*api.Run, error)
		if c.run != nil {
			run = func(file string) (*api.Run, error) {
				if file != q.Dir+"/a.md" {
					t.Errorf("asked about %q", file)
				}
				return c.run(file)
			}
		}
		got, err := engine.Engine{Run: run}.ChangeTodos(context.Background(), q, change)
		if err != nil {
			t.Fatal(err)
		}
		refusal := got.Results.Results[0].Error
		if refusal == nil || refusal.Code != api.CodeOutOfOrder || strings.Contains(refusal.Message, "looked") != c.names {
			t.Errorf("got %+v", refusal)
		}
	}
}

// A command that is interrupted while git runs writes nothing.
func TestAnInterruptedStartWritesNothing(t *testing.T) {
	t.Parallel()

	body := "---\nratchet: 1\nplan: p-11111111\nrepos: [app]\n---\n\n# A\n\n## One\n\n- [ ] a\n"
	q := folder(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"repos": {"app": "app"}}}`,
		"a.md":         body,
	})
	if err := os.Mkdir(q.Dir+"/app", 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := engine.Engine{
		Git: func() (git.Git, error) {
			cancel()
			return nil, ctx.Err()
		},
	}
	got, err := e.ChangeTodos(ctx, q, engine.TodoChange{
		Verb: engine.VerbStart, IDs: []string{plan.Parse([]byte(body)).Steps()[0].Todos[0].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := got.Results.Results[0]
	if result.OK || result.Error == nil || result.Error.Code != api.CodeIO ||
		!strings.Contains(result.Error.Message, "interrupted") || read(t, q.Dir+"/a.md") != body {
		t.Errorf("got %+v %+v\n%s", result, result.Error, read(t, q.Dir+"/a.md"))
	}
}

// swapped runs a command that changes todos while another program writes the
// file, between the lock and the read of it.
func swapped(t *testing.T, before, after string, change engine.TodoChange) api.Result {
	t.Helper()
	q := folder(t, map[string]string{"a.md": before})
	e := engine.WithWriter(engine.Engine{}, atLock(func() {
		if err := os.WriteFile(q.Dir+"/a.md", []byte(after), 0o644); err != nil {
			t.Error(err)
		}
	}))
	got, err := e.ChangeTodos(context.Background(), q, change)
	if err != nil {
		t.Fatal(err)
	}
	if now := read(t, q.Dir+"/a.md"); now != after {
		t.Errorf("%s wrote over the change:\n%s", change.Verb, now)
	}
	return got.Results.Results[0]
}

// Each rule of a command is applied to the bytes that are written over, so a
// close, a park, a mark or another plan that arrives before the write is seen.
func TestTheRulesAreAppliedUnderTheLock(t *testing.T) {
	t.Parallel()

	body := func(digit, first, mark string) string {
		return text(digit, "", "# A\n\n## One\n\n- ["+first+"] w\n\n## Two\n\n- ["+mark+"] a\n- [ ] b\n")
	}
	record := func(content string, row plan.Row) string {
		row.At, row.By = at(0), plan.RoleRatchet
		if row.Event == plan.EventPark {
			row.By = plan.RoleUser
		}
		if row.Step != "" {
			for _, s := range plan.Parse([]byte(content)).Steps() {
				if s.Title == row.Step {
					row.Step, row.Title = s.ID, s.Title
				}
			}
		}
		line, err := row.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return content + "\n## Record\n\n```ratchet-record\n" + line + "\n```\n"
	}
	closing := func(title string) plan.Row {
		return plan.Row{
			Event: plan.EventClose, Step: title, Relied: []plan.Relied{}, Trees: map[string]*string{}, Acks: []string{},
		}
	}
	for name, c := range map[string]struct {
		verb  engine.Verb
		mark  string
		after func(before string) string
		code  api.Code
	}{
		"start, parked": {
			verb: engine.VerbStart,
			mark: " ",
			after: func(b string) string {
				return record(b, plan.Row{Event: plan.EventPark, Reason: "later"})
			},
			code: api.CodeParked,
		},
		"done, parked": {
			verb: engine.VerbDone,
			mark: "/",
			after: func(b string) string {
				return record(b, plan.Row{Event: plan.EventPark, Reason: "later"})
			},
			code: api.CodeParked,
		},
		"skip, parked": {
			verb: engine.VerbSkip,
			mark: " ",
			after: func(b string) string {
				return record(b, plan.Row{Event: plan.EventPark, Reason: "later"})
			},
			code: api.CodeParked,
		},
		"reset, parked": {
			verb: engine.VerbReset,
			mark: "x",
			after: func(b string) string {
				return record(b, plan.Row{Event: plan.EventPark, Reason: "later"})
			},
			code: api.CodeParked,
		},
		"start, closed": {
			verb:  engine.VerbStart,
			mark:  " ",
			after: func(b string) string { return record(b, closing("Two")) },
			code:  api.CodeStepClosed,
		},
		"done, closed": {
			verb:  engine.VerbDone,
			mark:  "/",
			after: func(b string) string { return record(b, closing("Two")) },
			code:  api.CodeStepClosed,
		},
		"skip, closed": {
			verb:  engine.VerbSkip,
			mark:  " ",
			after: func(b string) string { return record(b, closing("Two")) },
			code:  api.CodeStepClosed,
		},
		"reset, closed": {
			verb:  engine.VerbReset,
			mark:  "x",
			after: func(b string) string { return record(b, closing("Two")) },
			code:  api.CodeStepClosed,
		},
		"start, ordered": {
			verb:  engine.VerbStart,
			mark:  " ",
			after: func(string) string { return body("1", " ", " ") },
			code:  api.CodeOutOfOrder,
		},
		"start, done": {
			verb:  engine.VerbStart,
			mark:  " ",
			after: func(string) string { return body("1", "x", "x") },
			code:  api.CodeTodoFinished,
		},
		"start, skipped": {
			verb:  engine.VerbStart,
			mark:  " ",
			after: func(string) string { return body("1", "x", "-") },
			code:  api.CodeTodoFinished,
		},
		"done, reset": {
			verb:  engine.VerbDone,
			mark:  "/",
			after: func(string) string { return body("1", "x", " ") },
			code:  api.CodeTodoNotStarted,
		},
		"done, skipped": {
			verb:  engine.VerbDone,
			mark:  "/",
			after: func(string) string { return body("1", "x", "-") },
			code:  api.CodeTodoFinished,
		},
		"skip, done": {
			verb:  engine.VerbSkip,
			mark:  " ",
			after: func(string) string { return body("1", "x", "x") },
			code:  api.CodeSkipDone,
		},
		"another plan": {
			verb:  engine.VerbStart,
			mark:  " ",
			after: func(string) string { return body("2", "x", " ") },
			code:  api.CodeIDChanged,
		},
	} {
		before := body("1", "x", c.mark)
		id := plan.Parse([]byte(before)).Steps()[1].Todos[0].ID
		result := swapped(t, before, c.after(before), engine.TodoChange{Verb: c.verb, IDs: []string{id}, Reason: "why"})
		if result.OK || result.Error == nil || result.Error.Code != c.code {
			t.Errorf("%s: got %+v %+v", name, result, result.Error)
		}
	}
}

// No command changes a file that holds another plan than the one that was
// found at the path, whatever the change is to.
func TestAChangeToAnotherPlanIsRefused(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		after string
		code  api.Code
	}{
		"another plan": {
			after: text("2", "", "# B\n"),
			code:  api.CodeIDChanged,
		},
		// The edit refuses this one itself.
		"a plan with no ID": {
			after: "---\nratchet: 1\n---\n\n# B\n",
			code:  api.CodeUnreadablePlan,
		},
	} {
		after := c.after
		q := folder(t, map[string]string{"a.md": text("1", "", "# A\n")})
		e := engine.WithWriter(engine.Engine{}, atLock(func() {
			if err := os.WriteFile(q.Dir+"/a.md", []byte(after), 0o644); err != nil {
				t.Error(err)
			}
		}))
		err := e.Change(context.Background(), q, q.Dir+"/a.md", plan.SetPriority(plan.PriorityP1).Apply)
		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != c.code || read(t, q.Dir+"/a.md") != after {
			t.Errorf("%s: got %v\n%s", name, err, read(t, q.Dir+"/a.md"))
		}
	}
}
