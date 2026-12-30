package plan_test

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// The parses of these read the same, so only the bytes show the change.
func TestAChangeThatTheParseDoesNotSeeIsRefused(t *testing.T) {
	t.Parallel()

	content := worked(t)
	item := todo(t, content, "Add the index")
	states := map[string]plan.State{item.ID: plan.StateSkipped}
	meant := marked(content, item.Mark, "-")
	mark := plan.Replaced(item.Mark, item.Mark+1, 1)
	if err := plan.Checked([]byte(content), []byte(meant), states, nil, mark); err != nil {
		t.Fatal(err)
	}

	comment := content[strings.Index(content, "# "):]
	comment = comment[:strings.Index(comment, "\n")+1]
	for name, after := range map[string]string{
		"a comment of the front matter": strings.Replace(meant, comment, "", 1),
		"a letter of that comment":      strings.Replace(meant, comment, "#!"+comment[2:], 1),
		"a blank line":                  strings.Replace(meant, "\n\n## Step 2", "\n## Step 2", 1),
		"the line endings":              strings.ReplaceAll(meant, "\n", "\r\n"),
		"a list marker":                 strings.Replace(meant, "-\t[ ] after", "*\t[ ] after", 1),
		"indentation":                   strings.Replace(meant, "  * [X]", "   * [X]", 1),
		"trailing blank lines":          meant + "\n\n",
	} {
		if after == meant {
			t.Fatalf("%s: nothing was changed", name)
		}
		err := plan.Checked([]byte(content), []byte(after), states, nil, mark)
		if err == nil {
			t.Error(name)
			continue
		}
		if !strings.Contains(err.Error(), "outside the change") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestKeysAreRefusedByTheLinesOfTheFile(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		content string
		line    int
		says    string
	}{
		"two todos of one text": {
			content: "## S\n\n- [ ] a\n- [ ] a\n",
			line:    4,
			says:    "lines 3 and 4",
		},
		"the same below a matter": {
			content: matter("group: g") + "## S\n\n- [ ] a\n- [ ] a\n",
			line:    7,
			says:    "lines 6 and 7",
		},
		"an unknown key": {
			content: matter("title: t"),
			line:    2,
			says:    "unknown key",
		},
		"a list": {
			content: matter("- a"),
			line:    2,
			says:    "mapping",
		},
		"a newer version": {
			content: matter("ratchet: 2"),
			line:    2,
			says:    "version 2",
		},
	} {
		_, err := apply(t, plan.AddPlanKeys(newID), c.content)
		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != api.CodeUnreadablePlan {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if refusal.Line != c.line || !strings.Contains(refusal.Message, c.says) {
			t.Errorf("%s: line %d, %q", name, refusal.Line, refusal.Message)
		}
	}

	// The YAML is valid, and a line cannot be added inside its braces.
	for _, content := range []string{"---\n{group: g}\n---\n", "---\n{ratchet: 1,\n group: g}\n---\n"} {
		_, err := apply(t, plan.AddPlanKeys(newID), content)
		wantRefusal(t, err, api.CodeIO, "flow mapping")
	}
}

// A carriage return and a line feed that an edit brings together are one
// ending.
func TestAnEndingThatIsAddedJoinsNoOther(t *testing.T) {
	t.Parallel()

	park := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	for name, content := range map[string]string{
		"at the end":      frontPrefix + "## S\n\n- [ ] a\r",
		"after html":      frontPrefix + "## S\n\n- [ ] a\n\n<div>\n</div>\r",
		"under a heading": frontPrefix + "## S\n\n- [ ] a\n\n## Record\r",
	} {
		got := applied(t, plan.AppendRows(park), content)
		p := plan.Parse([]byte(got))
		if len(p.Errors) > 0 || len(p.Rows) != 1 {
			t.Errorf("%s: %q: %v", name, got, p.Errors)
		}
		// The blank line before the heading, or before the block, is there.
		if first := lines(got)[len(lines(content))]; !blank(first) {
			t.Errorf("%s: %q follows the content", name, first)
		}
	}

	// The lines of the front matter end with a CR, and what follows the added
	// line is a blank line that ends with a LF.
	content := "---\rratchet: 1\rplan: p-1234abcd\r\n---\r"
	blankAfter := "---\rratchet: 1\rplan: p-1234abcd\r\n\n---\r"
	for _, content := range []string{content, blankAfter} {
		got := applied(t, plan.SetPriority(plan.PriorityP0), content)
		if added := len(lines(got)) - len(lines(content)); added != 1 {
			t.Errorf("%q gave %q, which adds %d lines", content, got, added)
		}
	}
	// Removing the line would bring a CR and a LF together.
	_, err := apply(t, plan.SetPriority(""), "---\rratchet: 1\rplan: p-1234abcd\rpriority: P1\r\n---\r")
	if err != nil {
		t.Error(err)
	}
	_, err = apply(t, plan.SetPriority(""), "---\rratchet: 1\rplan: p-1234abcd\rpriority: P1\r\n\n---\r")
	wantRefusal(t, err, api.CodeIO, "one ending")
}

func blank(line string) bool { return strings.TrimRight(line, "\r\n") == "" }

// The name of a key can be inside an earlier value.
func TestAValueIsFoundByItsColumn(t *testing.T) {
	t.Parallel()

	for content, want := range map[string]string{
		"---\n{ratchet: 1, plan: p-1234abcd, group: \"priority P2\", priority: P2}\n---\n": "---\n{ratchet: 1, plan: p-1234abcd, group: \"priority P2\", priority: P0}\n---\n",
		"---\n{ratchet: 1, plan: p-1234abcd, group: \"é P2\", \"priority\": 'P2'}\n---\n":  "---\n{ratchet: 1, plan: p-1234abcd, group: \"é P2\", \"priority\": 'P0'}\n---\n",
		// Counted as characters, the column would fall short, on the earlier P2.
		"---\n{ratchet: 1, plan: p-1234abcd, group: \"éééééééééééééééééééé P2\", priority: P2}\n---\n": "---\n{ratchet: 1, plan: p-1234abcd, group: \"éééééééééééééééééééé P2\", priority: P0}\n---\n",
		"---\n{ratchet: 1, plan: p-1234abcd, group: \"a\u2028b P2\", priority: P2}\n---\n":             "---\n{ratchet: 1, plan: p-1234abcd, group: \"a\u2028b P2\", priority: P0}\n---\n",
	} {
		if got := applied(t, plan.SetPriority(plan.PriorityP0), content); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestAnEditCopiesAllOfItsRows(t *testing.T) {
	t.Parallel()

	content := frontPrefix + "## S\n\n- [ ] a\n"
	step := plan.Parse([]byte(content)).Steps()[0]
	print := "before"
	trees := map[string]*string{"r": &print}
	acks := []string{"reviewed"}
	relied := []plan.Relied{{
		Run:  "make",
		Repo: "r",
		Dir:  ".",
		Step: step.ID,
		At:   signed.at,
	}}
	row := plan.Row{
		At: signed.at, Event: plan.EventClose, By: plan.RoleRatchet, Step: step.ID, Title: step.Title,
		Trees: trees, Acks: acks, Relied: relied,
	}
	edit := plan.AppendRows(row)
	want := applied(t, edit, content)

	print, acks[0], relied[0].Run = "after", "other", "other"
	trees["s"] = &print

	if got := applied(t, edit, content); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAVersionThatIsNotReadIsNotWritten(t *testing.T) {
	t.Parallel()

	got, err := apply(t, plan.RaiseVersion(99), worked(t))
	if err == nil || got != "" || !strings.Contains(err.Error(), "99") {
		t.Errorf("%q, %v", got, err)
	}
}

// YAML takes U+2028 for the end of a line and Ratchet's line edits do not, so
// the keys can be added by line to a result that cannot be read. The check of
// the result refuses it.
func TestKeysThatWouldNotGiveAReadablePlanByLines(t *testing.T) {
	t.Parallel()

	content := "---\n\u2028  priority: P1\n---\n\n# A\n"

	got, err := apply(t, plan.AddPlanKeys(newID), content)

	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeIO || !strings.Contains(refusal.Message, "by hand") {
		t.Errorf("got %q and %v", got, err)
	}
}
