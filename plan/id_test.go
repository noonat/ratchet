package plan_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// ids returns the ID of each step and todo of a plan that can be read, keyed by
// its title, and for a todo by the title and its text.
func ids(t *testing.T, content string) map[string]string {
	t.Helper()
	p := plan.Parse([]byte(content))
	if p.Errors != nil {
		t.Fatalf("errors %q", errorsOf(p))
	}
	out := map[string]string{}
	for _, s := range p.Steps() {
		out[s.Title] = s.ID
		for _, todo := range s.Todos {
			out[s.Title+": "+todo.Text] = todo.ID
		}
	}
	return out
}

// The expected IDs are the first 6 hex characters of what these print:
//
//	printf 'p-1234abcd\0Step 1: Add the export query' | sha256sum
//	printf 'p-1234abcd\0Step 1: Add the export query\0Write the caf\xc3\xa9 query' | sha256sum
//
// The todo is written with an e and a combining accent, wrapped, and marked up,
// so normalizing has to give the text of the second command.
func TestAPinnedID(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-3/5")

	got := ids(t, frontPrefix+"## Step 1: Add the `export` query\n\n- [ ] Write  the **cafe\u0301**\n  query\n")
	want := map[string]string{
		"Step 1: Add the export query":                             "s-e60b01",
		"Step 1: Add the export query: Write the cafe\u0301 query": "t-5d4751",
	}
	if !maps.Equal(got, want) {
		t.Errorf("IDs %q, want %q", got, want)
	}
}

func todoIDs(t *testing.T, content string) []string {
	t.Helper()
	got := ids(t, frontPrefix+content)
	var out []string
	for name, id := range got {
		if strings.HasPrefix(id, "t-") {
			out = append(out, name[:1]+" "+id)
		}
	}
	slices.Sort(out)
	return out
}

func TestOneTodoWrittenInSeveralWaysHasOneID(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-3/1")
	testutil.Covers(t, "ID-3/2")
	testutil.Covers(t, "ID-3/3")

	const plain = "## S\n\n- [ ] one two three four five [six](a) seven\n"
	want := todoIDs(t, plain)
	for name, content := range map[string]string{
		"wrapped after the third word": "## S\n\n- [ ] one two three\n  four five [six](a) seven\n",
		"wrapped after the fifth":      "## S\n\n- [ ] one two three four five\n  [six](a) seven\n",
		"bold":                         "## S\n\n- [ ] one **two three** four five [six](a) seven\n",
		"another URL":                  "## S\n\n- [ ] one two three four five [six](http://b/c) seven\n",
		"ticked":                       "## S\n\n- [x] one two three four five [six](a) seven\n",
		"tabs and line endings":        "## S\r\n\r\n- [/] one\ttwo  three four five [six](a)\r\n  seven\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := todoIDs(t, content); !slices.Equal(got, want) {
				t.Errorf("IDs %q, want %q", got, want)
			}
		})
	}
}

func TestOneTextInTwoStepsHasTwoIDs(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-3/4")

	got := ids(t, frontPrefix+"## A\n\n- [ ] test\n\n## B\n\n- [ ] test\n")
	if got["A: test"] == got["B: test"] || got["A: test"] == "" {
		t.Errorf("IDs %q", got)
	}
}

// Ratchet accepts that goldmark reads this code span over two lines its own
// way, and CommonMark gives "in 10)": an ID only has to be the same each time
// Ratchet reads the file. This fails when an upgrade changes the text, and with
// it the ID of such a todo.
func TestATextThatTheParserReadsItsOwnWay(t *testing.T) {
	t.Parallel()

	p := plan.Parse([]byte(frontPrefix + "## S\n\n- [ ] in```\n\t  10)\t```\n"))
	if got := p.Steps()[0].Todos[0].Text; got != "in10)" {
		t.Errorf("text %q", got)
	}
}

// Each kind of edit changes the IDs that ID-4 says and no other.
func TestWhatAnEditChanges(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-4/1")

	data, err := os.ReadFile("testdata/edited.md")
	if err != nil {
		t.Fatal(err)
	}
	fixture := string(data)
	before := ids(t, fixture)
	for _, tt := range []struct {
		name    string
		old     string
		new     string
		changed []string
	}{
		{
			name:    "a todo's words",
			old:     "- [ ] two",
			new:     "- [ ] three",
			changed: []string{"Step A: two"},
		},
		{
			name:    "a step's title",
			old:     "## Step A",
			new:     "## Step C",
			changed: []string{"Step A", "Step A: one", "Step A: two"},
		},
		{
			name: "another section",
			old:  "# Title\n\nProse.",
			new:  "# Other\n\nMore.\n\n## Context\n\nText.",
		},
		{
			name: "prose in a step",
			old:  "Notes.",
			new:  "Other notes.",
		},
		{
			name: "front matter",
			old:  "priority: P1",
			new:  "priority: P2\ngroup: g",
		},
		{
			name: "a mark",
			old:  "- [ ] two",
			new:  "- [x] two",
		},
		{
			name: "a step block",
			old:  "gates: [make]",
			new:  "gates: [make test]",
		},
		{
			name: "the record",
			old:  `"reason":"x"`,
			new:  `"reason":"y"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(fixture, tt.old) {
				t.Fatalf("the fixture has no %q", tt.old)
			}
			after := ids(t, strings.Replace(fixture, tt.old, tt.new, 1))
			// The sets of IDs are compared, and not the ID under each name,
			// which differs after an edit whatever the ID is made from.
			missing := func(from, in map[string]string) []string {
				var names []string
				for name, id := range from {
					if !slices.Contains(slices.Collect(maps.Values(in)), id) {
						names = append(names, name)
					}
				}
				slices.Sort(names)
				return names
			}
			gone, come := missing(before, after), missing(after, before)
			if !slices.Equal(gone, tt.changed) || len(come) != len(tt.changed) || len(after) != len(before) {
				t.Errorf("gone %q, come %q, want %q; IDs %q", gone, come, tt.changed, after)
			}
		})
	}
}

func TestIDsOfAPlanThatIsMoved(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-1/1")

	const content = frontPrefix + "## Step\n\n- [ ] a\n"
	read := func(path string) (string, map[string]string) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return plan.Parse(data).ID, ids(t, string(data))
	}
	first := filepath.Join(t.TempDir(), "a.md")
	if err := os.WriteFile(first, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	id, items := read(first)
	moved := filepath.Join(t.TempDir(), "001-b.md")
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	if gotID, got := read(moved); gotID != id || id != "p-1234abcd" || !maps.Equal(got, items) || len(items) != 2 {
		t.Errorf("IDs %s %q, then %s %q", id, items, gotID, got)
	}
}

func TestTwoItemsWithOneID(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-7/2")

	p := plan.Parse([]byte(frontPrefix + "## A\n\n- [ ] same\n- [x] *same*\n- [/] same\n\n## B\n\n- [ ] b\n\n## `B`\n\n- [ ] c\n"))
	want := func(line, first int, id string) string {
		return fmt.Sprintf("%d: the items at lines %d and %d both have the ID %s; change the text of one", line, first, line, id)
	}
	steps := p.Steps()
	equal(t, errorsOf(p), []string{
		want(8, 7, steps[0].Todos[0].ID),
		want(9, 7, steps[0].Todos[0].ID),
		want(15, 11, steps[1].ID),
	})
}

// Six hex characters are few enough that two texts can share them. These two
// were found by trying "todo 0", "todo 1" and so on, and both of these print a
// sum that starts ae3a11:
//
//	printf 'p-1234abcd\0A\0todo 4687' | sha256sum
//	printf 'p-1234abcd\0A\0todo 4769' | sha256sum
func TestACollisionOfTwoTextsIsRefused(t *testing.T) {
	t.Parallel()

	p := plan.Parse([]byte(frontPrefix + "## A\n\n- [ ] todo 4687\n- [ ] todo 4769\n"))
	equal(t, errorsOf(p), []string{"8: the items at lines 7 and 8 both have the ID t-ae3a11; change the text of one"})
}
