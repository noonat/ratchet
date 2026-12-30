package plan_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

const frontPrefix = "---\nratchet: 1\nplan: p-1234abcd\n---\n"

// body parses a plan whose body starts on line 5.
func body(t *testing.T, content string) *plan.Plan {
	t.Helper()
	return readable(t, frontPrefix+content)
}

// file parses a plan of the testdata folder, which has its own front matter.
func file(t *testing.T, name string) *plan.Plan {
	t.Helper()
	content, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return readable(t, string(content))
}

// readable parses a plan that has no error.
func readable(t *testing.T, content string) *plan.Plan {
	t.Helper()
	p := plan.Parse([]byte(content))
	if !p.IsPlan || p.Errors != nil {
		t.Fatalf("plan %+v, errors %q", p, errorsOf(p))
	}
	return p
}

var (
	kinds  = map[plan.SectionKind]string{plan.SectionKindProse: "prose", plan.SectionKindStep: "step", plan.SectionKindDecisions: "decisions"}
	states = map[plan.State]string{plan.StateOpen: " ", plan.StateInProgress: "/", plan.StateDone: "x", plan.StateSkipped: "-"}
)

// outline prints each section and its todos, and then each finding.
func outline(p *plan.Plan) []string {
	var out []string
	for _, s := range p.Sections {
		out = append(out, fmt.Sprintf("%d %s %q", s.Line, kinds[s.Kind], s.Title))
		for _, todo := range s.Todos {
			out = append(out, fmt.Sprintf("%d [%s] %q", todo.Line, states[todo.State], todo.Text))
		}
	}
	for _, f := range p.Findings {
		out = append(out, fmt.Sprintf("%d %s: %s", f.Line, f.Code, f.Message))
	}
	return out
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func unknown(line int, mark string) string {
	return fmt.Sprintf("%d unknown-mark: [%s] is not a mark, so this is not a todo; the marks are [ ], [/], [x] and [-]", line, mark)
}

func inDecisions(line int) string {
	return fmt.Sprintf("%d checkbox-in-decisions: a checkbox in the Decisions section is not a todo", line)
}

func TestSections(t *testing.T) {
	t.Parallel()

	p := file(t, "sections.md")
	equal(t, outline(p), []string{
		`5 prose "Background"`,
		`11 step "Step 1: Add it"`,
		`13 [ ] "a"`,
		`17 [x] "b"`,
		`21 [/] "c"`,
		`23 prose "Notes"`,
		`31 step "Step 2"`,
		`34 [-] "d"`,
	})
	var steps []string
	for _, s := range p.Steps() {
		steps = append(steps, s.Title)
	}
	equal(t, steps, []string{"Step 1: Add it", "Step 2"})
}

func TestASetextHeadingOpensAStep(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-4/2")

	equal(t, outline(body(t, "Step 1\n---\n\n- [ ] a\n")), []string{`5 step "Step 1"`, `8 [ ] "a"`})
}

func TestItemsAboveTheFirstSectionAreIgnored(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-5/2")

	p := body(t, "# Title\n\n- [ ] early\n- [x] too\n\n## Step\n\n- [ ] a\n")
	equal(t, outline(p), []string{`10 step "Step"`, `12 [ ] "a"`})
}

func TestDecisions(t *testing.T) {
	t.Parallel()

	p := file(t, "decisions.md")
	equal(t, outline(p), []string{
		`5 decisions "Decisions"`,
		`14 step "decisions"`,
		`16 [ ] "a"`,
		`18 decisions "Decisions"`,
		`22 decisions "Decisions"`,
		inDecisions(8),
		inDecisions(9),
		"18 decisions-repeated: a second Decisions section; the first is at line 5",
		inDecisions(20),
		"22 decisions-repeated: a second Decisions section; the first is at line 5",
	})
	if len(p.Steps()) != 1 {
		t.Errorf("steps %v", p.Steps())
	}
}

func TestCheckboxes(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/1")

	p := body(t, "## Step\n\n- [x] hyphen\n\n* [x] star\n\n+ [x] plus\n\n1. [x] numbered\n\n- [X] capital\n- [ ]\ttab\n")
	equal(t, outline(p), []string{
		`5 step "Step"`,
		`7 [x] "hyphen"`,
		`9 [x] "star"`,
		`11 [x] "plus"`,
		`13 [x] "numbered"`,
		`15 [x] "capital"`,
		`16 [ ] "tab"`,
	})
}

func TestNestedTodos(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-4/4")

	p := body(t, "## Step\n\n- [ ] one\n  - [x] two\n    - [/] three\n- plain\n\n  text\n\n  1. [-] under a plain item\n")
	equal(t, outline(p), []string{
		`5 step "Step"`,
		`7 [ ] "one"`,
		`8 [x] "two"`,
		`9 [/] "three"`,
		`14 [-] "under a plain item"`,
	})
}

func TestCheckboxesInCodeAreNotTodos(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-4/3")

	p := file(t, "code.md")
	equal(t, outline(p), []string{`5 prose "Step"`})
}

func TestWhatIsNotACheckbox(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/7")

	p := body(t, "## Step\n\n"+
		"> - [ ] quoted\n> - [?] too\n\n"+
		"- > - [ ] quoted in an item\n"+
		"- **[ ] bold**\n"+
		"- \\[ ] escaped\n"+
		"- `[ ]` code\n"+
		"- [link](u) words\n"+
		"- [x](u) a link with a mark's letter\n"+
		"- [x][r] a reference\n"+
		"- [x]: a colon\n"+
		"- [x](not a link\n"+
		"- [x][undefined]\n"+
		"- [1]text\n"+
		"- [?]text\n"+
		"- [^1] a footnote of two characters\n"+
		"- text [ ] later\n"+
		"-     [ ] code in an item\n"+
		"- [r] a link\n\n"+
		"[r]: /u\n\n"+
		"[ ] a paragraph\n")
	equal(t, outline(p), []string{`5 prose "Step"`})
}

func TestAMistypedCheckboxIsAFinding(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/5")
	testutil.Covers(t, "FMT-6/6")

	const spaced = "%d unknown-mark: [%s] is not followed by a space and the todo's text, so this is not a todo"
	const inside = "%d unknown-mark: the list item starts with a %s, not a paragraph, so [%s] is not a todo"
	p := body(t, "## Step\n\n"+
		"- [ x] a\n"+ // 7
		"- [x ] a\n"+
		"- [  ] a\n"+
		"- [ ]\u00a0a\n"+
		"- [\u00a0] a\n"+
		"- [ ]\n"+ // 12
		"- [x]\n  wrapped under its mark\n"+
		"- [ ] \n"+ // 15
		"- [?]\n"+
		"- ### [ ] heading\n"+
		"- [ ] setext\n  ---\n"+ // 18
		"- [ x] a | b\n  --- | ---\n"+ // 20
		"- | [-] c |\n  |---|\n"+ // 22
		"- [ ] a lazy line\n--\n"+ // 24
		"\n- [ ] a | b\n  --- | ---\n") // 27
	equal(t, outline(p), []string{
		`5 step "Step"`,
		`24 [ ] "a lazy line --"`,
		unknown(7, " x"),
		unknown(8, "x "),
		unknown(9, "  "),
		fmt.Sprintf(spaced, 10, " "),
		unknown(11, "\u00a0"),
		fmt.Sprintf(spaced, 12, " "),
		fmt.Sprintf(spaced, 13, "x"),
		fmt.Sprintf(spaced, 15, " "),
		unknown(16, "?"),
		fmt.Sprintf(inside, 17, "heading", " "),
		fmt.Sprintf(inside, 18, "heading", " "),
		fmt.Sprintf(inside, 20, "table", " x"),
		fmt.Sprintf(inside, 22, "table", "-"),
		fmt.Sprintf(inside, 27, "table", " "),
	})
}

// Ordinary bracketed text starts a list item often, and is no mistyped mark.
func TestBracketsThatAreNoCheckbox(t *testing.T) {
	t.Parallel()

	p := body(t, "## Step\n\n"+
		"- [x](u) a link\n- [x](u)\n- [ ](u) a link with no words\n- [1]text\n- [1](u) a footnote link\n"+
		"- [a][r] a reference\n- [r][] a collapsed one\n- [r] a shortcut\n- [x]: not a definition\n"+
		"- [^1] a footnote\n- [12] a number\n- [TODO] a label\n- [[wiki]] link\n- [!NOTE] a callout\n"+
		"- [r]\n- ## [1]text\n- [a](u) | b\n  --- | ---\n- #\n- ##\n- [x]\n\n[r]: /u\n[x]: /u\n")
	equal(t, outline(p), []string{`5 prose "Step"`})
}

func TestUnknownMarks(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/3")

	p := body(t, "- [~] early\n\n## Step\n\n- [?] thing\n- [] none\n- [é] wide\n- [y] *b*\n\n> - [?] quoted\n")
	equal(t, outline(p), []string{
		`7 prose "Step"`,
		unknown(9, "?"),
		unknown(10, ""),
		unknown(11, "é"),
		unknown(12, "y"),
	})
}

func TestTodoText(t *testing.T) {
	t.Parallel()

	p := body(t, "## Step\n\n"+
		"- [ ]   Some   **bold** _em_ ~~gone~~ `co  de`\n  wrapped\\\n  hard [a *link*](u \"t\") ![an image](i) <b>x</b> <https://e.x> &amp; \\*\n\n"+
		"  A second paragraph is not the text.\n"+
		"- [x] `code` first\n"+
		"- [ ] [a](u) link first\n"+
		"- \n  [ ] on the next line\n"+
		"- [x] with a definition\n"+
		"- [ ] \n  text on the next line\n\n"+
		"[x]: /u\n")
	equal(t, outline(p), []string{
		`5 step "Step"`,
		`7 [ ] "Some bold em gone co de wrapped hard a link an image x https://e.x & *"`,
		`12 [x] "code first"`,
		`13 [ ] "a link first"`,
		`15 [ ] "on the next line"`,
		`16 [x] "with a definition"`,
		`17 [ ] "text on the next line"`,
	})
}

func TestATodosURLIsNotInItsText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/4")

	p := body(t, "## A\n\n- [ ] read [the guide](https://a.example)\n\n## B\n\n- [ ] read [the guide](https://b.example)\n")
	equal(t, outline(p), []string{`5 step "A"`, `7 [ ] "read the guide"`, `9 step "B"`, `11 [ ] "read the guide"`})
}

// The mark's offset is where a write changes the file.
func TestMarkIsTheMarksOffset(t *testing.T) {
	t.Parallel()

	content := "\ufeff" + strings.ReplaceAll(frontPrefix+"## Step\n\n- [ ] a\n-\t[/] b\n  - [x] c\n- \n  [-] d\n\n10. [X] e\n", "\n", "\r\n")
	p := plan.Parse([]byte(content))
	var got []string
	for _, todo := range p.Steps()[0].Todos {
		got = append(got, content[todo.Mark-1:todo.Mark+4])
	}
	equal(t, got, []string{"[ ] a", "[/] b", "[x] c", "[-] d", "[X] e"})
}

func TestLineEndings(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-4/1")

	const content = frontPrefix + "The\ntitle\n=\n\n## Step\n\n- [ ] one\n  two\n- [x] three\n"
	for name, ending := range map[string]string{"CRLF": "\r\n", "CR": "\r"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(strings.ReplaceAll(content, "\n", ending)))
			if p.ID != "p-1234abcd" || p.Errors != nil || p.Title != "The title" {
				t.Errorf("plan %+v, errors %q", p, errorsOf(p))
			}
			equal(t, outline(p), []string{`9 step "Step"`, `11 [ ] "one two"`, `13 [x] "three"`})
		})
	}
}

func TestTitle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "the first level-1 heading",
			content: "text\n\n# The *title*\n\n# Another\n\n## Step\n\n- [ ] a\n",
			want:    "The title",
		},
		{
			name:    "under a prose section",
			content: "## Background\n\n# Title\n\n## Step\n\n- [ ] a\n",
			want:    "Title",
		},
		{
			name:    "after the first step",
			content: "## Step\n\n- [ ] a\n\n# Late\n",
			want:    "",
		},
		{
			name:    "between two steps",
			content: "## A\n\n- [ ] a\n\n# Late\n\n## B\n\n- [ ] b\n",
			want:    "",
		},
		{
			name:    "inside the first step, above its todos",
			content: "## Step\n\n# Late\n\n- [ ] a\n",
			want:    "",
		},
		{
			name:    "no steps",
			content: "## Notes\n\n# Title\n",
			want:    "Title",
		},
		{
			name:    "no heading",
			content: "## Step\n\n- [ ] a\n",
			want:    "",
		},
		{
			name:    "in a quote",
			content: "> # Quoted\n\n## Step\n\n- [ ] a\n",
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := body(t, tt.content).Title; got != tt.want {
				t.Errorf("title %q, want %q", got, tt.want)
			}
		})
	}
}

// A link, a reference and a definition have (, [ or : against the bracket. Text
// against a mark was meant as a checkbox.
func TestAMarkAgainstItsTextIsAFinding(t *testing.T) {
	t.Parallel()

	const spaced = "%d unknown-mark: [%s] is not followed by a space and the todo's text, so this is not a todo"
	p := body(t, "## Step\n\n- [ ]text\n- [x]text\n- [X]text\n- [/]text\n- [-]text\n- [ ] a\n")
	equal(t, outline(p), []string{
		`5 step "Step"`,
		`12 [ ] "a"`,
		fmt.Sprintf(spaced, 7, " "),
		fmt.Sprintf(spaced, 8, "x"),
		fmt.Sprintf(spaced, 9, "X"),
		fmt.Sprintf(spaced, 10, "/"),
		fmt.Sprintf(spaced, 11, "-"),
	})
}

// A todo's lines are those of the file, also where a break is inside emphasis,
// and one that shows nothing is not among them.
func TestTheLinesOfATodo(t *testing.T) {
	t.Parallel()

	p := plan.Parse([]byte("---\nratchet: 1\nplan: p-11111111\n---\n\n## S\n\n- [ ] One *two\n  three* four\n  <i></i>\n  five\n"))
	got := p.Steps()[0].Todos[0].Lines
	if want := []string{"One two", "three four", "five"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestATodoReadAsHTMLIsReported(t *testing.T) {
	t.Parallel()

	const front = "---\nratchet: 1\nplan: p-11111111\n---\n\n"
	for body, want := range map[string][]int{
		"## S\n\n<details>\n- [ ] a\n1. [x] b\n</details>\n":   {9, 10},
		"## S\n\n<div>\n<!--\n- [ ] a\n-->\n- [ ] b\n</div>\n": {12},
		"## S\n\n- item\n\n  <div>\n  - [/] a\n  </div>\n":     {11},
		"## S\n\n<!--\n- [ ] a\n\n- [ ] b\n-->\n":              nil,
		"## S\n\n> <div>\n> - [ ] a\n":                         nil,
		"## Decisions\n\n<div>\n- [ ] a\n</div>\n":             nil,
		"<div>\n- [ ] above every step\n</div>\n\n## S\n":      nil,
		"## S\n\n<div>\n- a\n[ ] b\n- [?] c\n</div>\n":         nil,
	} {
		var got []int
		for _, f := range plan.Parse([]byte(front + body)).Findings {
			if f.Code == api.FindingCodeUnknownMark {
				got = append(got, f.Line)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: got the lines %v, want %v", body, got, want)
		}
	}
}
