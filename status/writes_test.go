package status_test

import (
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// hashed returns the two hashes of the content.
func hashed(t *testing.T, content []byte) status.Hashes {
	t.Helper()
	hashes, err := status.Hash(plan.Parse(content))
	if err != nil {
		t.Fatalf("%v:\n%s", err, content)
	}
	return hashes
}

func TestEveryKindOfWriteLeavesTheReadyHashes(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/15")

	const front = "---\nratchet: 1\nplan: p-11111111\nrepos: [api]\n---\n\n"
	const body = "# A\n\n## S\n\n```ratchet\nacks: [reviewed]\n```\n\n- [ ] open\n- [/] begun\n- [x] finished\n"
	const record = "\n## Record\n\n```ratchet-record\n" +
		`{"at":"2026-03-01T10:00:00Z","event":"unpark","by":"user"}` + "\n```\n"
	content := []byte(front + body + record)
	parsed := plan.Parse(content)
	step := parsed.Steps()[0]
	open, begun, finished := step.Todos[0].ID, step.Todos[1].ID, step.Todos[2].ID
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	// appended returns an edit that appends one row of a user, with the fields
	// that the event has.
	appended := func(row plan.Row) plan.Edit {
		row.At = at
		if row.By == "" {
			row.By = plan.RoleUser
		}
		return plan.AppendRows(row)
	}
	ofStep := func(row plan.Row) plan.Edit {
		row.Step, row.Title = step.ID, step.Title
		return appended(row)
	}
	want := hashed(t, content)

	for name, c := range map[string]struct {
		content []byte
		edit    plan.Edit
	}{
		"start": {
			content: content,
			edit:    plan.StartTodo(open),
		},
		"finish": {
			content: content,
			edit:    plan.FinishTodo(begun),
		},
		"skip": {
			content: content,
			edit:    plan.SkipTodo(open, "r", at, plan.RoleAgent, "boss"),
		},
		"reset": {
			content: content,
			edit:    plan.ResetTodo(finished),
		},
		"a ready row": {
			content: content,
			edit: appended(plan.Row{
				Event:    plan.EventReady,
				Contract: want.Contract,
				Text:     want.Text,
			}),
		},
		"an unready row": {
			content: content,
			edit: appended(plan.Row{
				Event:  plan.EventUnready,
				Reason: "r",
			}),
		},
		"a park row": {
			content: content,
			edit: appended(plan.Row{
				Event:  plan.EventPark,
				Reason: "r",
			}),
		},
		"an unpark row": {
			content: content,
			edit:    appended(plan.Row{Event: plan.EventUnpark}),
		},
		"a block row": {
			content: content,
			edit: ofStep(plan.Row{
				Event:  plan.EventBlock,
				Reason: "r",
			}),
		},
		"an unblock row": {
			content: content,
			edit:    ofStep(plan.Row{Event: plan.EventUnblock}),
		},
		"a reopen row": {
			content: content,
			edit: ofStep(plan.Row{
				Event:  plan.EventReopen,
				Reason: "r",
			}),
		},
		"a start row": {
			content: content,
			edit: ofStep(plan.Row{
				Event: plan.EventStart,
				By:    plan.RoleRatchet,
				Trees: map[string]*string{"api": nil},
			}),
		},
		"an out_of_order row": {
			content: content,
			edit: ofStep(plan.Row{
				Event: plan.EventOutOfOrder,
				Todo:  open,
				Steps: []string{},
				Plans: []string{},
			}),
		},
		"the first record write": {
			content: []byte(front + body),
			edit: appended(plan.Row{
				Event:  plan.EventPark,
				Reason: "r",
			}),
		},
		"adding the keys": {
			content: []byte(strings.Replace(front, "ratchet: 1\nplan: p-11111111\n", "", 1) + body),
			edit:    plan.AddPlanKeys("p-22222222"),
		},
	} {
		got, err := c.edit.Apply(c.content)
		if err != nil || string(got) == string(c.content) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if hashes := hashed(t, got); hashes != want {
			t.Errorf("%s: got %+v, want %+v", name, hashes, want)
		}
	}

	// Raising the version changes the "ratchet" key alone. There is one version
	// that can be read, so what shows that a raise changes neither hash is that
	// the key is not among the values that are hashed.
	values, err := parsed.Hashed()
	if err != nil {
		t.Fatal(err)
	}
	if _, held := values.Front["ratchet"]; held || len(values.Front) != 1 {
		t.Errorf("the hashed front matter is %v", values.Front)
	}
}
