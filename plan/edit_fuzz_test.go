package plan_test

import (
	"bytes"
	"testing"

	"github.com/noonat/ratchet/plan"
)

// FuzzEdits checks that no edit of any content panics, changes its input or
// returns a plan that cannot be read for one that could. To fuzz it for 30
// seconds:
//
//	go test ./plan -run '^$' -fuzz FuzzEdits -fuzztime 30s
//
// Not parallel: testing.F has no Parallel.
func FuzzEdits(f *testing.F) {
	const step = "## S\n\n- [ ] a\n- [/] b\n- [x] c\n"
	for _, seed := range []string{
		frontPrefix + step,
		frontPrefix + step + "\n## Record\n\n```ratchet-record\n" + park + "\n```\n",
		frontPrefix + step + "\n## Record\n",
		"---\nratchet: 1\nplan: p-1234abcd\npriority: P2 # c\n---\n" + step,
		"\ufeff---\r\nratchet: 1\r\nplan: p-1234abcd\r\n---\r\n\r\n## S\r\n\r\n- [ ] a",
		// YAML breaks a line at these, and Markdown does not.
		"---\nratchet: 1\ngroup: \"a\u2028b\"\nplan: p-1234abcd\n---\n" + step,
		"---\n# c\u0085\u2029\nratchet: 1\nplan: p-1234abcd\npriority: P1\n---\n" + step,
		"---\n{ratchet: 1,\n plan: p-1234abcd}\n---\n" + step,
		"---\ngroup: g\n---\n" + step,
		"# T\n\n" + step,
		"---\n\n" + step,
		"",
	} {
		f.Add([]byte(seed))
	}
	row := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	f.Fuzz(func(t *testing.T, content []byte) {
		edits := []plan.Edit{
			plan.AppendRows(row),
			plan.AddPlanKeys(newID),
			plan.RaiseVersionBy(2, 2),
			plan.SetPriority(plan.PriorityP3),
			plan.SetPriority(""),
		}
		for _, s := range plan.Parse(content).Steps() {
			for _, item := range s.Todos {
				edits = append(edits, plan.StartTodo(item.ID), plan.FinishTodo(item.ID), plan.ResetTodo(item.ID), skip(item.ID, "r"))
			}
		}
		input := bytes.Clone(content)
		for i, edit := range edits {
			got, err := edit.Apply(input)
			if !bytes.Equal(input, content) {
				t.Fatalf("edit %d changed its input", i)
			}
			if err != nil || bytes.Equal(got, content) {
				continue
			}
			// RaiseVersion makes a plan that this version does not read.
			if p := plan.Parse(got); i != 2 && p.IsPlan && len(p.Errors) > len(plan.Parse(content).Errors) {
				t.Fatalf("edit %d of %q gave %q with %v", i, content, got, p.Errors)
			}
		}
	})
}
