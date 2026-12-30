package plan_test

import (
	"os"
	"strings"
	"testing"

	"github.com/noonat/ratchet/plan"
)

// The check of an edit trusts the ranges that the edit names, so each edit is
// compared with the whole text that it should give, where a comment, a blank
// line and prose are directly beside the target.
func TestEachEditChangesItsTargetAlone(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/edit/beside.md")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	without := func(lines ...string) string {
		out := content
		for _, line := range lines {
			out = strings.Replace(out, line, "", 1)
		}
		return out
	}
	replaced := func(old, new string) string { return strings.Replace(content, old, new, 1) }
	park := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	line, err := park.Encode()
	if err != nil {
		t.Fatal(err)
	}
	const lastRow = `"reason":"later"}` + "\n"
	rows := replaced(lastRow, lastRow+line+"\n")
	open, started, done := todo(t, content, "open").ID, todo(t, content, "started").ID, todo(t, content, "done").ID

	noRecord := content[:strings.Index(content, "\n## Record")]
	noPriority := without("priority: P2\n")
	noKeys := "---\n# above the group\ngroup: g\n# below the group\n\n---\n\nProse.\n"
	noMatter := "<!-- the first line -->\n\nProse.\n"

	for name, c := range map[string]struct {
		edit         plan.Edit
		content      string
		want         string
		skipRowAfter string
	}{
		"start": {
			edit:    plan.StartTodo(open),
			content: content,
			want:    replaced("- [ ] open", "- [/] open"),
		},
		"finish": {
			edit:    plan.FinishTodo(started),
			content: content,
			want:    replaced("- [/] started", "- [x] started"),
		},
		"reset": {
			edit:    plan.ResetTodo(done),
			content: content,
			want:    replaced("- [x] done", "- [ ] done"),
		},
		"skip": {
			edit:         skip(open, "r"),
			content:      content,
			want:         replaced("- [ ] open", "- [-] open"),
			skipRowAfter: lastRow,
		},
		"a row": {
			edit:    plan.AppendRows(park),
			content: content,
			want:    rows,
		},
		"the first row": {
			edit:    plan.AppendRows(park),
			content: noRecord,
			want:    noRecord + "\n## Record\n\n```ratchet-record\n" + line + "\n```\n",
		},
		"a new priority": {
			edit:    plan.SetPriority(plan.PriorityP0),
			content: content,
			want:    replaced("priority: P2", "priority: P0"),
		},
		"no priority": {
			edit:    plan.SetPriority(""),
			content: content,
			want:    noPriority,
		},
		"a priority": {
			edit:    plan.SetPriority(plan.PriorityP1),
			content: noPriority,
			want:    strings.Replace(noPriority, "plan: p-1234abcd\n", "plan: p-1234abcd\npriority: P1\n", 1),
		},
		"the version": {
			edit:    plan.RaiseVersionBy(2, 2),
			content: content,
			want:    replaced("ratchet: 1", "ratchet: 2"),
		},
		"keys": {
			edit:    plan.AddPlanKeys(newID),
			content: noKeys,
			want:    strings.Replace(noKeys, "---\n", "---\nratchet: 1\nplan: "+newID+"\n", 1),
		},
		"keys and fences": {
			edit:    plan.AddPlanKeys(newID),
			content: noMatter,
			want:    "---\nratchet: 1\nplan: " + newID + "\n---\n\n" + noMatter,
		},
	} {
		got := applied(t, c.edit, c.content)
		if c.skipRowAfter != "" {
			// The row of a skip holds hashes of the plan, and is taken out.
			before, after, found := strings.Cut(got, c.skipRowAfter)
			row, rest, cut := strings.Cut(after, "\n")
			if !found || !cut || !strings.Contains(row, `"event":"skip"`) {
				t.Errorf("%s: no row in %q", name, got)
				continue
			}
			got = before + c.skipRowAfter + rest
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// Two steps of one title have one ID.
func TestARowOfAStepThatIsTwoIsRefused(t *testing.T) {
	t.Parallel()

	content := frontPrefix + "## S\n\n- [ ] a\n\n## S\n\n- [ ] b\n"
	step := plan.Parse([]byte(content)).Steps()[0]
	row := plan.Row{At: signed.at, Event: plan.EventBlock, By: plan.RoleUser, Step: step.ID, Title: step.Title, Kind: plan.BlockKindImpossible, Note: "n"}

	got, err := apply(t, plan.AppendRows(row), content)

	if got != "" {
		t.Errorf("got %q", got)
	}
	wantRefusal(t, err, "id-changed", "more than one")
}
