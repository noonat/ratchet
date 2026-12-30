package plan_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// inTurn applies each edit to the result of the one before it, which reads the
// content afresh for every one. It is the reference of the test below.
func inTurn(content []byte, edits []plan.Edit) ([]byte, error) {
	for _, edit := range edits {
		next, err := edit.Apply(content)
		if err != nil {
			return nil, err
		}
		content = next
	}
	return content, nil
}

// A list of edits gives together what it gives in turn, or is refused. The seeds
// are fixed, so a failure comes back.
func TestComposeGivesWhatTheEditsGiveInTurn(t *testing.T) {
	t.Parallel()

	beside, err := os.ReadFile("testdata/edit/beside.md")
	if err != nil {
		t.Fatal(err)
	}
	var contents []string
	for _, content := range []string{worked(t), string(beside)} {
		for _, form := range forms(content) {
			contents = append(contents, form)
		}
	}
	contents = append(
		contents,
		frontPrefix+"## S\n\n- [ ] a\n- [ ] b\n- [x] c\n",
		"---\nratchet: 1\nplan: p-1234abcd\n---\n## S\n\n- [ ] a",
		frontPrefix+"## S\n\n- [ ] a\r",
		"---\ngroup: g\n---\n## S\n\n- [ ] a\n",
		frontPrefix+"## S\n\n- [ ] a\n\n## Record\n\n```ratchet-record\n\n```\n",
		"---\n{ratchet: 1, plan: p-1234abcd, priority: P2}\n---\n## S\n\n- [ ] a\n",
	)

	// The lists are in parts so that they run at the same time.
	for part := range 8 {
		t.Run(fmt.Sprintf("part %d", part), func(t *testing.T) {
			t.Parallel()

			random := rand.New(rand.NewPCG(1, uint64(part)))
			made, refused := 0, 0
			for n := range 500 {
				content := contents[random.IntN(len(contents))]
				pool := []plan.Edit{
					plan.SetPriority(plan.PriorityP0),
					plan.SetPriority(plan.PriorityP2),
					plan.SetPriority(""),
					plan.AddPlanKeys(newID),
					plan.RaiseVersion(1),
					plan.AppendRows(plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}),
					plan.AppendRows(),
				}
				const addKeys = 3
				p := plan.Parse([]byte(content))
				for _, step := range p.Steps() {
					pool = append(pool, plan.AppendRows(plan.Row{
						At: signed.at, Event: plan.EventBlock, By: plan.RoleUser, Step: step.ID, Title: step.Title,
						Kind: plan.BlockKindImpossible, Note: "n",
					}))
				}
				// Most of a list are todos, and a few todos, so that they meet.
				var todos []plan.Edit
				for _, step := range p.Steps() {
					for _, todo := range step.Todos[:min(len(step.Todos), 3)] {
						todos = append(todos, plan.StartTodo(todo.ID), plan.FinishTodo(todo.ID), plan.ResetTodo(todo.ID), skip(todo.ID, "r"))
					}
				}
				var edits []plan.Edit
				keys := false
				// Marks depend on the marks before them, and have to agree in full.
				marksOnly := true
				for range 1 + random.IntN(6) {
					if len(todos) > 0 && random.IntN(3) > 0 {
						edits = append(edits, todos[random.IntN(len(todos))])
					} else {
						i := random.IntN(len(pool))
						edits, marksOnly, keys = append(edits, pool[i]), false, keys || i == addKeys
					}
				}

				want, wantErr := inTurn([]byte(content), edits)
				got, err := plan.Compose(edits...).Apply([]byte(content))
				// What can be made in turn is refused together only where the edits
				// disagree. The keys are no exception to make: the edits after them
				// read a file that is no plan yet.
				if err != nil && wantErr == nil && (marksOnly || !keys && !strings.Contains(err.Error(), "twice")) {
					t.Fatalf("list %d of %q: %v, and in turn %v", n, content, err, wantErr)
				}
				switch {
				case err != nil:
					refused++
					if got != nil {
						t.Fatalf("list %d: a refusal with content", n)
					}
				case wantErr != nil:
					t.Fatalf("list %d of %q: made %q, and in turn %v", n, content, got, wantErr)
				case string(got) != string(want):
					t.Fatalf("list %d of %q: got %q, want %q", n, content, got, want)
				default:
					made++
				}
				// Inside another list it does the same.
				half := len(edits) / 2
				nested, nestedErr := plan.Compose(plan.Compose(edits[:half]...), plan.Compose(plan.Compose(edits[half:]...))).Apply([]byte(content))
				if (nestedErr == nil) != (err == nil) || string(nested) != string(got) {
					t.Fatalf("list %d: nested gave %q, %v", n, nested, nestedErr)
				}
			}
			// Both outcomes have to be common for the comparison to say much.
			if made < 100 || refused < 100 {
				t.Errorf("%d lists made and %d refused", made, refused)
			}
		})
	}
}

// Not parallel: it counts every parse of the package.
func TestComposeParsesTwiceHoweverManyTheEdits(t *testing.T) {
	var content strings.Builder
	content.WriteString(frontPrefix + "## S\n\n")
	for i := range 600 {
		fmt.Fprintf(&content, "- [ ] Todo %d\n", i)
	}
	var edits []plan.Edit
	for _, item := range plan.Parse([]byte(content.String())).Steps()[0].Todos {
		edits = append(edits, plan.StartTodo(item.ID), skip(item.ID, "r"))
	}
	for name, list := range map[string][]plan.Edit{
		"one edit":     edits[:1],
		"600 marks":    {},
		"600 skips":    {},
		"a list of it": {plan.Compose(edits[:1]...), plan.SetPriority(plan.PriorityP1)},
	} {
		for i := range 600 {
			switch name {
			case "600 marks":
				list = append(list, edits[2*i])
			case "600 skips":
				list = append(list, edits[2*i+1])
			}
		}
		parses := 0
		stop := plan.CountParses(func() { parses++ })
		_, err := plan.Compose(list...).Apply([]byte(content.String()))
		stop()
		if err != nil || parses != 2 {
			t.Errorf("%s: %d parses, %v", name, parses, err)
		}
	}
}

// A list inside a list is one list, in the order it is written.
func TestNestedListsAreMadeInTheirOrder(t *testing.T) {
	t.Parallel()

	content := frontPrefix + "## S\n\n- [ ] a\n"
	item := todo(t, content, "a")
	park := func(reason string) plan.Edit {
		return plan.AppendRows(plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: reason})
	}
	// Each mark is allowed only after the one before it.
	edits := plan.Compose(
		plan.Compose(park("one"), plan.StartTodo(item.ID)),
		plan.Compose(plan.Compose(plan.FinishTodo(item.ID), park("two")), plan.ResetTodo(item.ID)),
		plan.StartTodo(item.ID),
		park("three"),
	)
	got := applied(t, edits, content)

	p := plan.Parse([]byte(got))
	var reasons []string
	for _, row := range p.Rows {
		reasons = append(reasons, row.Reason)
	}
	if todo(t, got, "a").State != plan.StateInProgress || !slices.Equal(reasons, []string{"one", "two", "three"}) {
		t.Errorf("got %q", got)
	}
}

func TestAnEditOfNothingReturnsTheContent(t *testing.T) {
	t.Parallel()

	// Content that no edit of a plan would take is returned too.
	for _, content := range []string{worked(t), "# no plan", "---\n: [\n---\n", ""} {
		for name, edit := range map[string]plan.Edit{
			"the zero value": {},
			"an empty list":  plan.Compose(),
			"a list of them": plan.Compose(plan.Edit{}, plan.Compose()),
		} {
			if got := applied(t, edit, content); got != content {
				t.Errorf("%s of %q gave %q", name, content, got)
			}
		}
	}

	content := frontPrefix + "## S\n\n- [ ] a\n"
	start := plan.StartTodo(todo(t, content, "a").ID)
	if got, want := applied(t, plan.Compose(plan.Edit{}, start, plan.Compose()), content), applied(t, start, content); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// An error that names no target says which edit of a list it is.
func TestAFaultOfTheCallerNamesItsEdit(t *testing.T) {
	t.Parallel()

	content := frontPrefix + "## S\n\n- [ ] a\n"
	item := todo(t, content, "a")
	bad := plan.AppendRows(plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser})
	for name, c := range map[string]struct {
		edits []plan.Edit
		says  string
	}{
		"a row": {
			edits: []plan.Edit{plan.StartTodo(item.ID), bad, plan.FinishTodo(item.ID)},
			says:  "edit 2 of 3: writing a row",
		},
		"a row in a list": {
			edits: []plan.Edit{plan.Compose(plan.StartTodo(item.ID)), plan.Compose(bad)},
			says:  "edit 2 of 2: writing a row",
		},
		"a skip": {
			edits: []plan.Edit{plan.SetPriority(plan.PriorityP1), skip(item.ID, "")},
			says:  "edit 2 of 2: writing a row",
		},
		"the first of two": {
			edits: []plan.Edit{bad, plan.SetPriority("P9")},
			says:  "edit 1 of 2: writing a row",
		},
		"a priority that is none": {
			edits: []plan.Edit{plan.SetPriority("P9"), bad},
			says:  "edit 1 of 2",
		},
		"two priorities": {
			edits: []plan.Edit{plan.SetPriority(plan.PriorityP1), plan.SetPriority("")},
			says:  "edit 2 of 2: the priority is changed twice",
		},
		"two versions": {
			edits: []plan.Edit{plan.RaiseVersionBy(2, 3), plan.RaiseVersionBy(3, 3)},
			says:  "edit 2 of 2: the format version is changed twice",
		},
	} {
		got, err := apply(t, plan.Compose(c.edits...), content)
		var refusal *api.Refusal
		if got != "" || err == nil || errors.As(err, &refusal) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	_, err := apply(t, plan.Compose(plan.AddPlanKeys(newID), plan.AddPlanKeys(newID)), "# T\n")
	var refusal *api.Refusal
	if err == nil || errors.As(err, &refusal) || !strings.Contains(err.Error(), "edit 2 of 2: the keys are added twice") {
		t.Errorf("keys twice: %v", err)
	}
}

func TestEditsThatMeet(t *testing.T) {
	t.Parallel()

	content := frontPrefix + "## S\n\n- [ ] a\n"
	// The marks of one todo are made one after the other, and the last stays.
	item := todo(t, content, "a")
	edits := plan.Compose(
		plan.StartTodo(item.ID),
		plan.FinishTodo(item.ID),
		plan.ResetTodo(item.ID),
		skip(item.ID, "r"),
	)
	marked := applied(t, edits, content)
	if state := todo(t, marked, "a").State; state != plan.StateSkipped {
		t.Errorf("got %q", marked)
	}

	// Both add the one line, which is added once.
	got := applied(t, plan.Compose(plan.SetPriority(plan.PriorityP1), plan.SetPriority(plan.PriorityP1)), content)
	if strings.Count(got, "priority: P1") != 1 {
		t.Errorf("got %q", got)
	}

	// Removing the one line of a flow mapping takes the version with it.
	flow := "---\n{ratchet: 1, plan: p-1234abcd, priority: P2}\n---\n"
	_, err := apply(t, plan.Compose(plan.RaiseVersionBy(2, 2), plan.SetPriority("")), flow)
	wantRefusal(t, err, api.CodeIO, "the same place")
}
