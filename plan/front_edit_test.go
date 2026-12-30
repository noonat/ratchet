package plan_test

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

const newID = "p-0badcafe"

func TestAddingTheKeysKeepsCommentsAndOrder(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-12/3")

	const keys = "ratchet: 1\nplan: " + newID + "\n"
	for name, c := range map[string]struct {
		content string
		want    string
	}{
		"no front matter": {
			content: "# T\n\n## S\n\n- [ ] a\n",
			want:    "---\n" + keys + "---\n\n# T\n\n## S\n\n- [ ] a\n",
		},
		"an empty file": {
			content: "",
			want:    "---\n" + keys + "---\n",
		},
		"a blank line first": {
			content: "\n# T\n",
			want:    "---\n" + keys + "---\n\n# T\n",
		},
		"a byte order mark": {
			content: "\ufeff# T\n",
			want:    "\ufeff---\n" + keys + "---\n\n# T\n",
		},
		"crlf": {
			content: "# T\r\n",
			want:    crlf("---\n" + keys + "---\n\n# T\n"),
		},
		"a break first": {
			content: "---\n\n# T\n",
			want:    "---\n" + keys + "---\n\n---\n\n# T\n",
		},
		"empty matter": {
			content: "---\n---\n# T\n",
			want:    "---\n" + keys + "---\n# T\n",
		},
		"comments and keys": {
			content: "---\n# Why.\npriority: P1 # soon\ngroup: g\n---\n# T\n",
			want:    "---\n" + keys + "# Why.\npriority: P1 # soon\ngroup: g\n---\n# T\n",
		},
		"ratchet only": {
			content: "---\ngroup: g\nratchet: 1 # v\nrepos: [a]\n---\n",
			want:    "---\ngroup: g\nratchet: 1 # v\nplan: " + newID + "\nrepos: [a]\n---\n",
		},
		"indented keys": {
			content: "---\n  group: g\n---\n",
			want:    "---\n  ratchet: 1\n  plan: " + newID + "\n  group: g\n---\n",
		},
	} {
		got := applied(t, plan.AddPlanKeys(newID), c.content)
		if got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, c.want)
			continue
		}
		if p := plan.Parse([]byte(got)); p.ID != newID || len(p.Errors) > 0 {
			t.Errorf("%s: %q, %v", name, p.ID, p.Errors)
		}
	}
}

func TestKeysAreNotAdded(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		content string
		code    api.Code
	}{
		"to a plan": {
			content: frontPrefix,
			code:    api.CodeHasID,
		},
		"over another plan key": {
			content: "---\nplan: the big one\n---\n",
			code:    api.CodeHasID,
		},
		"over a plan with no ratchet": {
			content: "---\nplan: p-1234abcd\n---\n",
			code:    api.CodeHasID,
		},
		"beside an unknown key": {
			content: "---\ntitle: notes\n---\n",
			code:    api.CodeUnreadablePlan,
		},
		"to front matter that does not parse": {
			content: "---\n: [\n---\n",
			code:    api.CodeUnreadablePlan,
		},
		"to a list": {
			content: "---\n- a\n---\n",
			code:    api.CodeUnreadablePlan,
		},
		"to an unclosed plan": {
			content: "---\nratchet: 1\n",
			code:    api.CodeUnreadablePlan,
		},
		"to two todos of one text": {
			content: "## S\n\n- [ ] a\n- [ ] a\n",
			code:    api.CodeUnreadablePlan,
		},
		"to a newer plan": {
			content: "---\nratchet: 2\n---\n",
			code:    api.CodeUnreadablePlan,
		},
	} {
		got, err := apply(t, plan.AddPlanKeys(newID), c.content)
		if got != "" {
			t.Errorf("%s returned content", name)
		}
		wantRefusal(t, err, c.code)
	}
	for content, id := range map[string]string{frontPrefix: "p-1234abcd", "---\nplan: the big one\n---\n": ""} {
		_, err := apply(t, plan.AddPlanKeys(newID), content)
		var refusal *api.Refusal
		if !errors.As(err, &refusal) {
			t.Fatalf("%q: %v", content, err)
		}
		if got := refusal.Items; (id == "") != (len(got) == 0) || (id != "" && got[0].ID != id) {
			t.Errorf("%q: items %+v", content, got)
		}
	}
	for _, id := range []string{"", "p-1", "p-0badcafe\ngates: [rm]"} {
		got, err := apply(t, plan.AddPlanKeys(id), "# T\n")
		if err == nil || got != "" || !strings.Contains(err.Error(), "is not a plan ID") {
			t.Errorf("the ID %q gave %q, %v", id, got, err)
		}
	}
}

func TestSettingThePriority(t *testing.T) {
	t.Parallel()

	head := func(lines ...string) string {
		return matter(append([]string{"ratchet: 1", "plan: p-1234abcd"}, lines...)...) + "## S\n\n- [ ] a\n"
	}
	for name, c := range map[string]struct {
		content string
		want    string
		level   plan.Priority
	}{
		"replaces the value": {
			content: head("priority: P2 # after the audit"),
			want:    head("priority: P0 # after the audit"),
			level:   plan.PriorityP0,
		},
		"keeps quotes": {
			content: head(`priority:   "P2"  # P2`),
			want:    head(`priority:   "P0"  # P2`),
			level:   plan.PriorityP0,
		},
		"a later line": {
			content: head("priority:", "  P2"),
			want:    head("priority:", "  P0"),
			level:   plan.PriorityP0,
		},
		"a flow mapping": {
			content: "---\n{ratchet: 1, plan: p-1234abcd, group: P2, priority: P2}\n---\n",
			want:    "---\n{ratchet: 1, plan: p-1234abcd, group: P2, priority: P0}\n---\n",
			level:   plan.PriorityP0,
		},
		"adds after plan": {
			content: head("group: g"),
			want:    head("priority: P1", "group: g"),
			level:   plan.PriorityP1,
		},
		"adds below a comment of plan": {
			content: matter("plan: p-1234abcd # id", "ratchet: 1"),
			want:    matter("plan: p-1234abcd # id", "priority: P1", "ratchet: 1"),
			level:   plan.PriorityP1,
		},
		"adds with the indent": {
			content: matter("  ratchet: 1", "  plan: p-1234abcd"),
			want:    matter("  ratchet: 1", "  plan: p-1234abcd", "  priority: P1"),
			level:   plan.PriorityP1,
		},
		"adds in crlf": {
			content: crlf(head()),
			want:    crlf(head("priority: P3")),
			level:   plan.PriorityP3,
		},
		"after a byte order mark": {
			content: "\ufeff" + head("priority: P1"),
			want:    "\ufeff" + head("priority: P2"),
			level:   plan.PriorityP2,
		},
		"the level it has": {
			content: head("priority: 'P2'"),
			want:    head("priority: 'P2'"),
			level:   plan.PriorityP2,
		},
		"removes the line": {
			content: head("priority: P2 # c", "group: g"),
			want:    head("group: g"),
			level:   "",
		},
		"removes none": {
			content: head(),
			want:    head(),
			level:   "",
		},
		"with a body error": {
			content: head() + "- [ ] a\n",
			want:    head("priority: P1") + "- [ ] a\n",
			level:   plan.PriorityP1,
		},
	} {
		if got := applied(t, plan.SetPriority(c.level), c.content); got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, c.want)
		}
	}
}

func TestSettingAndRemovingAPriorityGivesTheFileBack(t *testing.T) {
	t.Parallel()

	content := strings.Replace(worked(t), "priority: P2 # after the audit\n", "", 1)
	for form, content := range forms(content) {
		set := applied(t, plan.SetPriority(plan.PriorityP1), content)
		if n := len(added(t, content, set)); n != 1 {
			t.Errorf("%s: %d lines added", form, n)
		}
		if got := applied(t, plan.SetPriority(""), set); got != content {
			t.Errorf("%s: got %q", form, got)
		}
	}
}

func TestThePriorityIsNotSet(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		content string
		level   plan.Priority
		code    api.Code
	}{
		"not a plan": {
			content: "# T\n",
			level:   plan.PriorityP1,
			code:    api.CodeNotAPlan,
		},
		"an anchor": {
			content: matter("ratchet: 1", "plan: p-1234abcd", "priority: &p P2"),
			level:   plan.PriorityP1,
			code:    api.CodeUnreadablePlan,
		},
		"an unknown key": {
			content: matter("ratchet: 1", "plan: p-1234abcd", "colour: red"),
			level:   plan.PriorityP1,
			code:    api.CodeUnreadablePlan,
		},
		"no plan key": {
			content: matter("ratchet: 1"),
			level:   plan.PriorityP1,
			code:    api.CodeUnreadablePlan,
		},
		"a missing repos": {
			content: matter("ratchet: 1", "plan: p-1234abcd") + "## S\n\n```ratchet\ngates: [make]\n```\n\n- [ ] a\n",
			level:   plan.PriorityP1,
			code:    api.CodeUnreadablePlan,
		},
		"a flow mapping with none": {
			content: "---\n{ratchet: 1, plan: p-1234abcd}\n---\n",
			level:   plan.PriorityP1,
			code:    api.CodeIO,
		},
		"one line with other keys": {
			content: "---\n{ratchet: 1, plan: p-1234abcd, priority: P2}\n---\n",
			level:   "",
			code:    api.CodeIO,
		},
		"a value on a later line": {
			content: matter("ratchet: 1", "plan: p-1234abcd", "priority:", "  P2"),
			level:   "",
			code:    api.CodeIO,
		},
	} {
		got, err := apply(t, plan.SetPriority(c.level), c.content)
		if got != "" {
			t.Errorf("%s returned %q", name, got)
		}
		wantRefusal(t, err, c.code)
	}
	if got, err := apply(t, plan.SetPriority("P4\ngroup: x"), frontPrefix); err == nil || got != "" {
		t.Errorf("a level that is none gave %q", got)
	}
}

// The newer version is one that no Ratchet reads yet.
func TestRaisingTheVersionChangesOnlyItsLine(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-13/1")

	content := strings.Replace(worked(t), "ratchet: 1\n", "ratchet: 1 # the format\n", 1)
	for form, content := range forms(content) {
		item := todo(t, content, "Add the index")
		got := applied(t, plan.Compose(plan.FinishTodo(item.ID), plan.RaiseVersionBy(2, 2)), content)

		want := strings.Replace(marked(content, item.Mark, "x"), "ratchet: 1 #", "ratchet: 2 #", 1)
		if got != want {
			t.Errorf("%s: got %q", form, got)
		}
		p := plan.Parse([]byte(got))
		if p.Version != 2 || len(p.Errors) != 1 {
			t.Errorf("%s: version %d, errors %v", form, p.Version, p.Errors)
		}
		// Raising it again, or to an older one, changes nothing, and nothing else
		// of it is edited by this version of Ratchet.
		_, err := apply(t, plan.RaiseVersionBy(2, 2), got)
		wantRefusal(t, err, api.CodeUnreadablePlan)
		for _, older := range []int{1, 0} {
			if same := applied(t, plan.RaiseVersion(older), content); same != content {
				t.Errorf("%s: got %q", form, same)
			}
		}
	}
}

// Removing the key's line would leave its value behind.
func TestAPriorityOverTwoLinesIsNotRemoved(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"priority:\n  P2", "? priority\n: P2"} {
		got, err := apply(t, plan.SetPriority(""), matter("ratchet: 1", "plan: p-1234abcd", value))
		if got != "" {
			t.Errorf("%q returned content", value)
		}
		wantRefusal(t, err, api.CodeIO, "more than one line")
	}
}
