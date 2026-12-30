package markdown_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
)

// shape prints the blocks' nesting, with the text of those that have some.
func shape(blocks []*markdown.Block) string {
	var out []string
	for _, b := range blocks {
		s := kinds[b.Kind]
		if b.Info != "" {
			s += " " + b.Info
		}
		switch {
		case len(b.Children) > 0:
			s += "(" + shape(b.Children) + ")"
		case len(b.Lines) > 0:
			s += fmt.Sprintf(" %q", b.Content())
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// The expected nesting is what commonmark.js 0.31.2 gives, but for the tables,
// which it does not have. goldmark on its own reads none of the nested items
// after a tab, and so loses their checkboxes.
func TestBlocksWithTabsAndLazyLines(t *testing.T) {
	t.Parallel()

	const nested = `list(item(paragraph "a\n", list(item(paragraph "b\n"))))`
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "spaces before a tab",
			src:  "- a\n  \t- b\n",
			want: nested,
		},
		{
			name: "after a blank line",
			src:  "- a\n\n  \t- b\n",
			want: nested,
		},
		{
			name: "under a number",
			src:  "1. a\n   \t- b\n",
			want: nested,
		},
		{
			name: "two items",
			src:  "- a\n  \t- b\n  \t- c\n",
			want: `list(item(paragraph "a\n", list(item(paragraph "b\n"), item(paragraph "c\n"))))`,
		},
		{
			name: "under a bare marker",
			src:  "-\n  \t- b\n",
			want: `list(item(list(item(paragraph "b\n"))))`,
		},
		{
			name: "a tab after a quote",
			src:  "> \t- a\n",
			want: `quote(list(item(paragraph "a\n")))`,
		},
		{
			name: "a tab alone after a quote",
			src:  "> \t>\n",
			want: `quote(quote)`,
		},
		{
			name: "tabs between markers",
			src:  "- a\n  -\t  - [ ] b\n",
			want: `list(item(paragraph "a\n", list(item(list(item(paragraph "[ ] b\n"))))))`,
		},
		{
			name: "a fence after two markers",
			src:  "- -\t  ```ratchet\n",
			want: `list(item(list(item(fenced ratchet))))`,
		},
		{
			name: "code keeps its tabs",
			src:  "- ```\n  \t-\tx\n  \t\t> y\n  ```\n",
			want: `list(item(fenced "\t-\tx\n\t\t> y\n"))`,
		},
		{
			name: "code after a cut tab",
			src:  "- a\n\n\t\t-\tb\n",
			want: `list(item(paragraph "a\n", indented "  -\tb\n"))`,
		},
		{
			name: "a fence that cuts a tab",
			src:  "  ```\n\tx\n  ```\n",
			want: `fenced "  x\n"`,
		},
		{
			name: "a tab in a continuation line",
			src:  "- a\n  2.\tb\n",
			want: `list(item(paragraph "a\n2.\tb\n"))`,
		},
		{
			name: "another marker in an empty item",
			src:  "- \n  1. a\n",
			want: `list(item(list(item(paragraph "a\n"))))`,
		},
		{
			name: "an item that starts blank",
			src:  "- \n\n  1. a\n",
			want: `list(item), list(item(paragraph "a\n"))`,
		},
		{
			name: "after an empty nested item",
			src:  "1. 1. \n\n\t -\t[ ] x\n",
			want: `list(item(list(item), list(item(paragraph "[ ] x\n"))))`,
		},
		{
			name: "a lazy line of dashes",
			src:  "- [ ] a\n--\n",
			want: `list(item(paragraph "[ ] a\n--\n"))`,
		},
		{
			name: "in a quote",
			src:  "> a\n|-|\n",
			want: `quote(paragraph "a\n|-|\n")`,
		},
		{
			name: "short of the item's indentation",
			src:  "> - a\n >\t--\n",
			want: `quote(list(item(paragraph "a\n--\n")))`,
		},
		{
			name: "a table in an item",
			src:  "- a | b\n  --|--\n",
			want: `list(item(table(row(cell "a\n", cell "b\n"))))`,
		},
		{
			name: "a table in a quote in an item",
			src:  "- > |a|\n  > |-|\n",
			want: `list(item(quote(table(row(cell "a\n")))))`,
		},
		{
			name: "a table in an item in a quote",
			src:  ">  - |a|\n> \t\t|-|\n",
			want: `quote(list(item(table(row(cell "a\n")))))`,
		},
		{
			name: "a tab that stops short in a quote",
			src:  ">  - |a|\n> \t|-|\n",
			want: `quote(list(item(paragraph "|a|\n|-|\n")))`,
		},
		{
			name: "a lazy delimiter of a colon",
			src:  "- a\n:-\n",
			want: `list(item(paragraph "a\n:-\n"))`,
		},
		{
			name: "a table above a lazy pipe",
			src:  "- |a|\n  |-|\n|\n",
			want: `list(item(table(row(cell "a\n"), row(cell))))`,
		},
		{
			name: "code after two tabs under a marker",
			src:  "-\t\t-\n",
			want: `list(item(indented "  -\n"))`,
		},
		{
			name: "code after two tabs under a number",
			src:  "2)\t\ta\n",
			want: `list(item(indented " a\n"))`,
		},
		{
			name: "a lazy line under a long number",
			src:  "10. a\n--\n",
			want: `list(item(paragraph "a\n--\n"))`,
		},
		{
			name: "a lazy line under a plus",
			src:  "+\t:\n:-\t\n",
			want: `list(item(paragraph ":\n:-\n"))`,
		},
		{
			name: "a lazy line under a bracket",
			src:  "2)\t--\n-|\n",
			want: `list(item(paragraph "--\n-|\n"))`,
		},
		{
			name: "a quote written with and without a space",
			src:  ">- a\n>  --\n",
			want: `quote(list(item(paragraph "a\n--\n")))`,
		},
		{
			name: "a blank line in an empty item",
			src:  "-\n\t\n\t-a\n",
			want: `list(item), indented "-a\n"`,
		},
		{
			name: "a table after wide spacing",
			src:  "-      a\n\n  |a|\n  |-|\n",
			want: `list(item(indented " a\n", table(row(cell "a\n"))))`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shape(markdown.Parse([]byte(tt.src)).Blocks); got != tt.want {
				t.Errorf("%q gives\n%s\nwant\n%s", tt.src, got, tt.want)
			}
		})
	}
}

func TestInlineTextAfterATab(t *testing.T) {
	t.Parallel()

	for src, want := range map[string]string{
		// A tab at the end of a line that is only markers is no hard break.
		"a\n2.\t\nb\n": `"a" soft "2." soft "b"`,
		"a  \nb\n":     `"a" hard "b"`,
		"a\\\nb\n":     `"a" hard "b"`,
		// The line of a code span that starts like a marker keeps its tab.
		"`a\n10)\tb`\n":       `code("a 10)\tb")`,
		"<x y=\"\n10)\t\">\n": `html("<x y=\"\n10)\t\">")`,
		"```a\n10)\t`\n\nb\n": "",
		"|```\n2)-\t```\n":    `"|" code(" 2)-\t")`,
	} {
		t.Run(strings.ReplaceAll(src, "/", ""), func(t *testing.T) {
			t.Parallel()
			if got := tree(markdown.Parse([]byte(src)).Blocks[0].Inline); got != want {
				t.Errorf("%q gives %s, want %s", src, got, want)
			}
		})
	}
}

func TestInfoResolvesEscapes(t *testing.T) {
	t.Parallel()

	doc := markdown.Parse([]byte("```rat&#99;h\\et  a\\.b\nx\n```\n"))
	if got := doc.Blocks[0].Info; got != `ratch\et  a.b` {
		t.Errorf("info %q", got)
	}
}
