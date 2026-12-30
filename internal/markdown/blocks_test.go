package markdown_test

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
)

var kinds = map[markdown.Kind]string{
	markdown.KindParagraph: "paragraph", markdown.KindHeading: "heading", markdown.KindList: "list",
	markdown.KindItem: "item", markdown.KindQuote: "quote", markdown.KindFencedCode: "fenced",
	markdown.KindIndentedCode: "indented", markdown.KindHTML: "html", markdown.KindBreak: "break",
	markdown.KindTable: "table", markdown.KindRow: "row", markdown.KindCell: "cell",
	markdown.KindLinkDefinition: "definition",
}

// outline prints one line for each block: its depth as indentation, its kind,
// its line and the bytes of its range.
func outline(src string, blocks []*markdown.Block) string {
	var out strings.Builder
	var walk func(level int, blocks []*markdown.Block)
	walk = func(level int, blocks []*markdown.Block) {
		for _, b := range blocks {
			fmt.Fprintf(&out, "%s%s d%d L%d", strings.Repeat(". ", level), kinds[b.Kind], b.Depth, b.Line)
			if b.Kind == markdown.KindHeading {
				fmt.Fprintf(&out, " level=%d", b.Level)
			}
			if b.Ordered {
				fmt.Fprintf(&out, " first=%d", b.First)
			}
			if b.Info != "" {
				fmt.Fprintf(&out, " info=%q", b.Info)
			}
			if b.Align != nil {
				fmt.Fprintf(&out, " align=%v", b.Align)
			}
			fmt.Fprintf(&out, " %q\n", src[b.Start:b.End])
			walk(level+1, b.Children)
		}
	}
	walk(0, blocks)
	return out.String()
}

func flatten(blocks []*markdown.Block) []*markdown.Block {
	var out []*markdown.Block
	for _, b := range blocks {
		out = append(out, b)
		out = append(out, flatten(b.Children)...)
	}
	return out
}

func TestBlocks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "headings and a break",
			src:  "# One #\n\nTwo\nlines\n---\n\n  Three\n  ===\n\n***\n#\n",
			want: `heading d0 L1 level=1 "# One #"
heading d0 L3 level=2 "Two\nlines\n---"
heading d0 L7 level=1 "Three\n  ==="
break d0 L10 "***"
heading d0 L11 level=1 "#"
`,
		},
		{
			name: "lists",
			src:  "- a\n  wrapped\n  - b\n\n    c\n\n-\n\n3) d\n4) e\n",
			want: `list d0 L1 "- a\n  wrapped\n  - b\n\n    c\n\n-"
. item d0 L1 "- a\n  wrapped\n  - b\n\n    c"
. . paragraph d1 L1 "a\n  wrapped"
. . list d1 L3 "- b\n\n    c"
. . . item d1 L3 "- b\n\n    c"
. . . . paragraph d2 L3 "b"
. . . . paragraph d2 L5 "c"
. item d0 L7 "-"
list d0 L9 first=3 "3) d\n4) e"
. item d0 L9 "3) d"
. . paragraph d1 L9 "d"
. item d0 L10 "4) e"
. . paragraph d1 L10 "e"
`,
		},
		{
			name: "quotes",
			src:  "> a\nlazy\n>\n> > - b\n> >\n> c\n>\n\nd\n",
			want: `quote d0 L1 "> a\nlazy\n>\n> > - b\n> >\n> c\n>"
. paragraph d1 L1 "a\nlazy"
. quote d1 L4 "> - b"
. . list d2 L4 "- b"
. . . item d2 L4 "- b"
. . . . paragraph d3 L4 "b"
. paragraph d1 L6 "c"
paragraph d0 L9 "d"
`,
		},
		{
			name: "fences",
			src:  "```ratchet  \na: 1\n\n```\n~~~ ratchet yaml\n~~~\n- ```\n  b\n```\nc\n\n    d\n\n    e\n\nf\n\n``` x\ng\n\n\n",
			want: `fenced d0 L1 info="ratchet" "` + "```" + `ratchet  \na: 1\n\n` + "```" + `"
fenced d0 L5 info="ratchet yaml" "~~~ ratchet yaml\n~~~"
list d0 L7 "- ` + "```" + `\n  b"
. item d0 L7 "- ` + "```" + `\n  b"
. . fenced d1 L7 "` + "```" + `\n  b"
fenced d0 L9 "` + "```" + `\nc\n\n    d\n\n    e\n\nf\n\n` + "```" + ` x\ng\n\n"
`,
		},
		{
			name: "indented code, HTML and a definition",
			src:  "     d\n\n    e\n\nf\n\n  <!-- g\nh -->\ni\n\n<div>\nj\n\n[k]: /u\n\n[l]: /v\n",
			want: `indented d0 L1 " d\n\n    e"
paragraph d0 L5 "f"
html d0 L7 "  <!-- g\nh -->"
paragraph d0 L9 "i"
html d0 L11 "<div>\nj"
definition d0 L14 "[k]: /u"
definition d0 L16 "[l]: /v"
`,
		},
		{
			name: "empty cells",
			src:  "| a | |\n|---|---|\n|| b |\n",
			want: `table d0 L1 align=[0 0] "| a | |\n|---|---|\n|| b |"
. row d0 L1 "| a | |"
. . cell d0 L1 "a"
. . cell d0 L1 ""
. row d0 L3 "|| b |"
. . cell d0 L3 ""
. . cell d0 L3 "b"
`,
		},
		{
			name: "a table after a paragraph",
			src:  "text\n| a | b | c | d |\n|---|:--|--:|:-:|\n| 1 |\n\nafter\n",
			want: `paragraph d0 L1 "text"
table d0 L2 align=[0 1 3 2] "| a | b | c | d |\n|---|:--|--:|:-:|\n| 1 |"
. row d0 L2 "| a | b | c | d |"
. . cell d0 L2 "a"
. . cell d0 L2 "b"
. . cell d0 L2 "c"
. . cell d0 L2 "d"
. row d0 L4 "| 1 |"
. . cell d0 L4 "1"
. . cell d0 L4 ""
. . cell d0 L4 ""
. . cell d0 L4 ""
paragraph d0 L6 "after"
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := outline(tt.src, markdown.Parse([]byte(tt.src)).Blocks); got != tt.want {
				t.Errorf("got:\n%swant:\n%s", got, tt.want)
			}
		})
	}
}

func TestLinesOfABlock(t *testing.T) {
	t.Parallel()

	// A tab that the item's indentation cuts in two is given as spaces.
	const src = "- [/] one\n  two\n\n  ```\n\tx\n  ```\n\n> <!--\n> -->\n"
	doc := markdown.Parse([]byte(src))
	var got []string
	for _, b := range flatten(doc.Blocks) {
		for _, l := range b.Lines {
			got = append(got, fmt.Sprintf("%s %q %q", kinds[b.Kind], src[l.Start:l.End], l.Text))
		}
	}
	want := []string{
		`paragraph "[/] one" "[/] one"`,
		`paragraph "two" "two"`,
		`fenced "x" "  x"`,
		`html "<!--" "<!--"`,
		`html "-->" "-->"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	code := flatten(doc.Blocks)[3]
	if got := code.Content(); got != "  x\n" {
		t.Errorf("content %q", got)
	}
}

// A tab after a marker can belong to it in part, and goldmark's own position
// for the block then counts columns that are not bytes.
func TestBlocksAfterATab(t *testing.T) {
	t.Parallel()

	const src = ">\t# h\n>\t***\n>\t```\n>\tx\n>\t```\n>\t- a\n\n>\t#\n"
	want := `quote d0 L1 ">\t# h\n>\t***\n>\t` + "```" + `\n>\tx\n>\t` + "```" + `\n>\t- a"
. heading d1 L1 level=1 "# h"
. break d1 L2 "***"
. fenced d1 L3 "` + "```" + `\n>\tx\n>\t` + "```" + `"
. list d1 L6 "- a"
. . item d1 L6 "- a"
. . . paragraph d2 L6 "a"
quote d0 L8 ">\t#"
. heading d1 L8 level=1 "#"
`
	if got := outline(src, markdown.Parse([]byte(src)).Blocks); got != want {
		t.Errorf("got:\n%swant:\n%s", got, want)
	}
}

// The expected ranges are written with line feeds, and each is looked for in
// the file as it is written with the ending.
func TestEveryLineEndingGivesTheSameBlocks(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/line_endings.md")
	if err != nil {
		t.Fatal(err)
	}
	fixture := string(data)
	// Each block's line and its range.
	want := []struct {
		kind string
		line int
		text string
	}{
		{
			kind: "heading",
			line: 5,
			text: "Title\n=====",
		},
		{
			kind: "list",
			line: 8,
			text: "- [ ] one\n  two *three*\n\n  ```ratchet\n  files: []\n\n  k: v\n  ```",
		},
		{
			kind: "item",
			line: 8,
			text: "- [ ] one\n  two *three*\n\n  ```ratchet\n  files: []\n\n  k: v\n  ```",
		},
		{
			kind: "paragraph",
			line: 8,
			text: "[ ] one\n  two *three*",
		},
		{
			kind: "fenced",
			line: 11,
			text: "```ratchet\n  files: []\n\n  k: v\n  ```",
		},
		{
			kind: "quote",
			line: 17,
			text: "> <!--\n> -->",
		},
		{
			kind: "html",
			line: 17,
			text: "<!--\n> -->",
		},
		{
			kind: "table",
			line: 20,
			text: "| a |\n|---|\n| b\\",
		},
		{
			kind: "row",
			line: 20,
			text: "| a |",
		},
		{
			kind: "cell",
			line: 20,
			text: "a",
		},
		{
			kind: "row",
			line: 22,
			text: "| b\\",
		},
		{
			kind: "cell",
			line: 22,
			text: "b\\",
		},
		{
			kind: "paragraph",
			line: 24,
			text: "four  \nfive",
		},
	}
	for _, ending := range []string{"\n", "\r\n", "\r"} {
		for _, mark := range []string{"", "\ufeff"} {
			t.Run(strconv.Quote(mark+ending), func(t *testing.T) {
				t.Parallel()
				write := func(s string) string { return strings.ReplaceAll(s, "\n", ending) }
				src := mark + write(fixture)
				doc := markdown.Parse([]byte(src))

				matter := doc.FrontMatter
				if matter == nil || matter.Content != "ratchet: 1\n" || matter.Start != len(mark) ||
					src[matter.Start:matter.End] != write("---\nratchet: 1\n---") {
					t.Fatalf("front matter %+v", matter)
				}
				got := flatten(doc.Blocks)
				if len(got) != len(want) {
					t.Fatalf("got:\n%s", outline(src, doc.Blocks))
				}
				for i, w := range want {
					b := got[i]
					start := strings.Index(src, write(w.text))
					// The first cell's and the last cell's letters are in
					// earlier words too.
					if w.kind == "cell" {
						start = strings.Index(src, write("| "+w.text)) + 2
					}
					end := start + len(write(w.text))
					if kinds[b.Kind] != w.kind || b.Line != w.line || b.Start != start || b.End != end {
						t.Errorf(
							"block %d is %s L%d %d:%d %q, want %s L%d %d:%d",
							i,
							kinds[b.Kind],
							b.Line,
							b.Start,
							b.End,
							src[b.Start:b.End],
							w.kind,
							w.line,
							start,
							end,
						)
					}
				}

				var lines []string
				for _, b := range got {
					for _, l := range b.Lines {
						if src[l.Start:l.End] != l.Text {
							t.Errorf("a line of %s is %q in the file and %q in the block", kinds[b.Kind], src[l.Start:l.End], l.Text)
						}
						lines = append(lines, l.Text)
					}
				}
				wantLines := []string{"Title", "[ ] one", "two *three*", "files: []", "", "k: v", "<!--", "-->", "a", "b\\", "four  ", "five"}
				if !slices.Equal(lines, wantLines) {
					t.Errorf("lines %q", lines)
				}

				last := got[len(got)-1].Inline
				wantInline := []markdown.Inline{
					{
						Kind:  markdown.InlineKindText,
						Start: strings.Index(src, "four"),
						Text:  "four",
					},
					{
						Kind:  markdown.InlineKindHardBreak,
						Start: strings.Index(src, "four") + len("four"),
					},
					{
						Kind:  markdown.InlineKindText,
						Start: strings.Index(src, "five"),
						Text:  "five",
					},
				}
				if len(last) != 3 || last[0].Start != wantInline[0].Start || last[2].Start != wantInline[2].Start ||
					tree(last) != tree(wantInline) {
					t.Errorf("inline %s %+v", tree(last), last)
				}

				for offset := range len(src) {
					// A line starts after each ending, and the line feed of a
					// CRLF is on the line it ends.
					before := strings.Count(strings.ReplaceAll(src[:offset], "\r\n", "\n"), "\n") +
						strings.Count(strings.ReplaceAll(src[:offset], "\r\n", "\n"), "\r")
					if ending == "\r\n" && offset > 0 && src[offset-1] == '\r' {
						before--
					}
					if line := doc.Line(offset); line != before+1 {
						t.Fatalf("offset %d is on line %d, want %d", offset, line, before+1)
					}
				}
			})
		}
	}
}

func TestFrontMatter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		src      string
		content  string
		found    bool
		unclosed bool
		opening  string
		first    string
	}{
		{
			name:    "two lines of ---",
			src:     "--- \na: 1\nb: 2\n---\t\ntext\n",
			content: "a: 1\nb: 2\n",
			found:   true,
			first:   `paragraph d0 L5 "text"`,
		},
		{
			name:  "nothing between them",
			src:   "---\n---\n",
			found: true,
		},
		{
			name:    "no ending on the last",
			src:     "---\na: 1\n---",
			content: "a: 1\n",
			found:   true,
		},
		{
			name:  "a blank line first",
			src:   "\n---\na: 1\n---\n",
			first: `break d0 L2 "---"`,
		},
		{
			name:  "four hyphens",
			src:   "----\na: 1\n---\n",
			first: `break d0 L1 "----"`,
		},
		{
			name:  "indented",
			src:   " ---\na: 1\n---\n",
			first: `break d0 L1 "---"`,
		},
		{
			name:     "never closed",
			src:      "---\na: 1\n----\n \nb\n",
			unclosed: true,
			opening:  "a: 1\n----\n",
			first:    `break d0 L1 "---"`,
		},
		{
			name:     "only the first line",
			src:      "---",
			unclosed: true,
			first:    `break d0 L1 "---"`,
		},
		{
			name: "empty file",
			src:  "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := markdown.Parse([]byte(tt.src))
			if (doc.FrontMatter != nil) != tt.found || doc.Unclosed != tt.unclosed {
				t.Fatalf("front matter %+v, unclosed %v", doc.FrontMatter, doc.Unclosed)
			}
			if tt.found && doc.FrontMatter.Content != tt.content {
				t.Errorf("content %q, want %q", doc.FrontMatter.Content, tt.content)
			}
			if doc.Opening != tt.opening {
				t.Errorf("opening %q, want %q", doc.Opening, tt.opening)
			}
			first, _, _ := strings.Cut(outline(tt.src, doc.Blocks), "\n")
			if first != tt.first {
				t.Errorf("first block %q, want %q", first, tt.first)
			}
		})
	}
}

// GitHub's other extensions and the usual ones of other tools stay text.
func TestOnlyTablesAndStrikethroughExtendCommonMark(t *testing.T) {
	t.Parallel()

	const src = "- [ ] see www.example.com and https://example.com[^1]\n\nTerm\n: definition\n\n[^1]: note\n\n\"q\" -- ~~gone~~\n\n|a|\n|-|\n"
	doc := markdown.Parse([]byte(src))
	var got []string
	for _, b := range flatten(doc.Blocks) {
		got = append(got, kinds[b.Kind]+" "+tree(b.Inline))
	}
	want := []string{
		"list ", "item ",
		// [^1] is a reference link to the definition below, as in CommonMark.
		`paragraph "[ ] see www.example.com and https://example.com" link(note "" "^1")`,
		`paragraph "Term" soft ": definition"`,
		"definition ",
		`paragraph "\"q\" -- " del("gone")`,
		"table ", "row ", `cell "a"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A fence with no closing line ends where the file or the list or quote around
// it does.
func TestWhetherAFenceIsClosed(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		body   string
		closed bool
	}{
		"closed": {
			body:   "```a\nx\n```\n",
			closed: true,
		},
		"closed with no line ending": {
			body:   "```a\nx\n```",
			closed: true,
		},
		"closed in a quote": {
			body:   "> ```a\n> x\n> ```\n",
			closed: true,
		},
		"closed by a longer line": {
			body:   "~~~a\n~~~~  \n",
			closed: true,
		},
		"the end of the file": {
			body: "```a\nx\n",
		},
		"a shorter line": {
			body: "````a\n```\n",
		},
		"the other character": {
			body: "```a\n~~~\n",
		},
		"a quote that ends first": {
			body: "> ```a\n> x\n```\n",
		},
		"a list item that ends": {
			body: "- ```a\n  x\ny\n  ```\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := markdown.Parse([]byte(tt.body))
			var found []*markdown.Block
			var walk func(blocks []*markdown.Block)
			walk = func(blocks []*markdown.Block) {
				for _, b := range blocks {
					if b.Kind == markdown.KindFencedCode && b.Info == "a" {
						found = append(found, b)
					}
					walk(b.Children)
				}
			}
			walk(doc.Blocks)
			if len(found) == 0 || found[0].Closed != tt.closed {
				t.Errorf("fences %+v, want closed %v", found, tt.closed)
			}
		})
	}
}

// The lines that would open a fence are given whether or not they open one.
func TestFenceLines(t *testing.T) {
	t.Parallel()

	doc := markdown.Parse([]byte("---\n```a\n---\n```sh\n> - 2) ~~~~ b&amp;c \n```d` e\n``x\ntext ```\n~~~e` \n\t```\n- \n"))
	want := []markdown.FenceLine{
		{
			Line:   4,
			Char:   '`',
			Length: 3,
			Info:   "sh",
		},
		{
			Line:   5,
			Char:   '~',
			Length: 4,
			Info:   "b&c",
		},
		{
			Line:   9,
			Char:   '~',
			Length: 3,
			Info:   "e`",
		},
		{
			Line:   10,
			Char:   '`',
			Length: 3,
		},
	}
	if !slices.Equal(doc.FenceLines, want) {
		t.Errorf("lines %+v, want %+v", doc.FenceLines, want)
	}
}
