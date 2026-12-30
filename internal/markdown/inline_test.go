package markdown_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
)

// tree prints inline nodes on one line. It leaves out where each starts.
func tree(nodes []markdown.Inline) string {
	var out []string
	for _, n := range nodes {
		switch n.Kind {
		case markdown.InlineKindText:
			out = append(out, fmt.Sprintf("%q", n.Text))
		case markdown.InlineKindSoftBreak:
			out = append(out, "soft")
		case markdown.InlineKindHardBreak:
			out = append(out, "hard")
		case markdown.InlineKindEmphasis:
			out = append(out, "em("+tree(n.Children)+")")
		case markdown.InlineKindStrong:
			out = append(out, "strong("+tree(n.Children)+")")
		case markdown.InlineKindStrikethrough:
			out = append(out, "del("+tree(n.Children)+")")
		case markdown.InlineKindCodeSpan:
			out = append(out, fmt.Sprintf("code(%q)", n.Text))
		case markdown.InlineKindHTML:
			out = append(out, fmt.Sprintf("html(%q)", n.Text))
		case markdown.InlineKindLink:
			out = append(out, fmt.Sprintf("link(%s %q %s)", n.Target, n.Title, tree(n.Children)))
		case markdown.InlineKindImage:
			out = append(out, fmt.Sprintf("image(%s %q %s)", n.Target, n.Title, tree(n.Children)))
		}
	}
	return strings.Join(out, " ")
}

func TestInline(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "a mark that goldmark splits",
			src:  "[/] one",
			want: `"[/] one"`,
		},
		{
			name: "emphasis",
			src:  "*a* __b__ ~~c *d*~~",
			want: `em("a") " " strong("b") " " del("c " em("d"))`,
		},
		{
			name: "code",
			src:  "` a ` `` b`c `` `d\ne` `&amp;\\*`",
			want: `code("a") " " code("b` + "`" + `c") " " code("d e") " " code("&amp;\\*")`,
		},
		{
			name: "escapes and entities",
			src:  `\*a\* \a &amp;&copy; &#65;&#x42;&#X43; &CounterClockwiseContourIntegral; \\`,
			want: `"*a* \\a &© ABC ∳ \\"`,
		},
		{
			name: "an escaped reference",
			src:  `\&amp; &\amp;`,
			want: `"&amp; &\\amp;"`,
		},
		{
			name: "no reference",
			src:  "& &; &amp &nosuch; &#; &#x; &#12345678; &#x1234567; &#1a; a&",
			want: `"& &; &amp &nosuch; &#; &#x; &#12345678; &#x1234567; &#1a; a&"`,
		},
		{
			name: "numbers that are no character",
			src:  "&#0; &#1114112; &#xD800; &#128;",
			want: `"� � � \u0080"`,
		},
		{
			name: "links",
			src:  `[a \[](x\)y&amp;z "t\"&amp;") [b](<c d> 'e') [r] ![i *j*](k "l&amp;m")` + "\n\n[r]: /u%20v\\_ 'w'",
			want: `link(x)y&z "t\"&" "a [") " " link(c d "e" "b") " " link(/u%20v_ "w" "r") " " image(k "l&m" "i " em("j"))`,
		},
		{
			name: "autolinks",
			src:  `<a@b.com> <https://e.x/a%20b?q=\*&amp;>`,
			want: `link(mailto:a@b.com "" "a@b.com") " " link(https://e.x/a%20b?q=\*&amp; "" "https://e.x/a%20b?q=\\*&amp;")`,
		},
		{
			name: "HTML",
			src:  "<b>x</b> <span\na=\"1\">",
			want: `html("<b>") "x" html("</b>") " " html("<span\na=\"1\">")`,
		},
		{
			name: "breaks",
			src:  "a\nb\\\nc  \nd\n*\ne",
			want: `"a" soft "b" hard "c" hard "d" soft "*" soft "e"`,
		},
		{
			name: "a break right after a node",
			src:  "`a`\nb",
			want: `code("a") soft "b"`,
		},
		{
			name: "a pipe in a table's code",
			src:  "| `a\\|b` \\| |\n|---|",
			want: `code("a|b") " |"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			blocks := flatten(markdown.Parse([]byte(tt.src)).Blocks)
			i := slices.IndexFunc(blocks, func(b *markdown.Block) bool { return b.Inline != nil })
			if i < 0 {
				t.Fatal("no block has inline text")
			}
			if got := tree(blocks[i].Inline); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// A reference link definition can turn a checkbox into a link, and what follows
// it is then found by its start.
func TestInlineNodesSayWhereTheyStart(t *testing.T) {
	t.Parallel()

	const src = "[x] *a* **b** ~~c~~ `d` <e> <f@g.h> [i](j) ![k](l) m\nn\n\n[x]: /u\n"
	var got []string
	for _, n := range markdown.Parse([]byte(src)).Blocks[0].Inline {
		got = append(got, fmt.Sprintf("%.3s", src[n.Start:]))
		for _, child := range n.Children {
			got = append(got, fmt.Sprintf("in %.1s", src[child.Start:]))
		}
	}
	want := []string{
		"[x]", "in x", " *a", "*a*", "in a", " **", "**b", "in b", " ~~", "~~c", "in c", " `d", "`d`",
		" <e", "<e>", " <f", "<f@", "in f", " [i", "[i]", "in i", " ![", "![k", "in k", " m\n", "\nn\n", "n\n\n",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
