package plan_test

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/plan"
)

// Each case changes something that no edit means to, beside the change that it
// does mean, and the check refuses the result.
func TestAResultThatChangesMoreIsRefused(t *testing.T) {
	t.Parallel()

	content := worked(t)
	item := todo(t, content, "Add the index")
	states := map[string]plan.State{item.ID: plan.StateSkipped}
	meant := marked(content, item.Mark, "-")
	if err := plan.Checked([]byte(content), []byte(meant), states, nil, plan.Replaced(item.Mark, item.Mark+1, 1)); err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]struct {
		old  string
		new  string
		says string
	}{
		"a todo's text": {
			old:  "Measure it first",
			new:  "Measure it last",
			says: "text",
		},
		"another todo's mark": {
			old:  "- [ ] Write",
			new:  "- [x] Write",
			says: "todo",
		},
		"a todo that is gone": {
			old:  "  * [X] Keep the old one\n",
			new:  "",
			says: "text",
		},
		"prose": {
			old:  "The export streams.",
			new:  "The export waits.",
			says: "text",
		},
		"a link's target": {
			old:  "docs/export.md",
			new:  "docs/other.md",
			says: "text",
		},
		"a step's block": {
			old:  "acks: [reviewed]",
			new:  "acks: [other]",
			says: "text",
		},
		"the title": {
			old:  "# Export invoices",
			new:  "# Export bills",
			says: "text",
		},
		"a block that is added": {
			old:  "## Step 2",
			new:  "---\n\n## Step 2",
			says: "text",
		},
		"the front matter": {
			old:  "  - make check",
			new:  "  - make test",
			says: "front matter",
		},
		"a key that is gone": {
			old:  "gates:\n  - make check\n",
			new:  "",
			says: "front matter",
		},
		"a row": {
			old:  `"reason":"x"`,
			new:  `"reason":"y"`,
			says: "record",
		},
		"a row that is gone": {
			old:  `{"at":"2026-12-21T09:14:41Z","event":"unpark","by":"user"}` + "\n",
			new:  "",
			says: "record",
		},
		"a plan that cannot be read": {
			old:  "```ratchet-record",
			new:  "```ratchet-recrd",
			says: "read",
		},
	} {
		after := strings.Replace(meant, change.old, change.new, 1)
		if after == meant {
			t.Fatalf("%s: nothing was changed", name)
		}
		err := plan.Checked([]byte(content), []byte(after), states, nil)
		wantRefusal(t, err, api.CodeIO, change.says)
		if err == nil {
			t.Error(name)
		}
	}

	// The change that is meant has to be there.
	wantRefusal(t, plan.Checked([]byte(content), []byte(content), states, nil), api.CodeIO, "todo")
	park := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	wantRefusal(t, plan.Checked([]byte(content), []byte(content), nil, []plan.Row{park}), api.CodeIO, "record")
}

func TestAResultWithoutTheNewValueIsRefused(t *testing.T) {
	t.Parallel()

	content := []byte(worked(t))
	level := plan.PriorityP0
	for name, err := range map[string]error{
		"the ID":       plan.CheckedValues(content, content, newID, 0, nil),
		"the version":  plan.CheckedValues(content, content, "", 2, nil),
		"the priority": plan.CheckedValues(content, content, "", 0, &level),
	} {
		if err == nil {
			t.Error(name)
		}
		wantRefusal(t, err, api.CodeIO, "new value")
	}
}
