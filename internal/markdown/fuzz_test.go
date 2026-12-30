package markdown_test

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
)

// FuzzParse checks that ranges stay inside the file and inside their parents,
// that blocks do not overlap, and that a quote and a list item start at their
// marker. Not parallel: testing.F has no Parallel.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"---\nratchet: 1\n---\n# t\n\n- [ ] a\n\n  ```ratchet\n  gates: [x]\n  ```\n",
		"> a\n>\n> - b\n>\n> > c\r\n\r\n|a|b|\r|-|-|\r|1|\n",
		"- ```\n\ta\n\n<!--\n-->\n[x]: /u\nb\n===\n*\n-\n1. \t\n",
		"\ufeff```\n\n\n",
		"* ```\n\t0\n <A00>\n0",
		"     0",
		">\t#\n",
		"   *\t\t0",
		"- a\n  \t- b\n> \t>\n- -\t  ```\n\t\tx",
		"- \n  1. a\n- [ ] a\n--\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, content []byte) {
		doc := markdown.Parse(content)
		var check func(start, end int, blocks []*markdown.Block)
		check = func(start, end int, blocks []*markdown.Block) {
			for _, b := range blocks {
				if b.Start < start || b.End < b.Start || b.End > end {
					t.Fatalf("block %+v is not inside %d:%d, or overlaps the one before", *b, start, end)
				}
				for _, l := range b.Lines {
					if l.Start < b.Start || l.End < l.Start || l.End > b.End {
						t.Fatalf("line %+v is not inside block %d:%d", l, b.Start, b.End)
					}
				}
				var markers string
				switch b.Kind {
				case markdown.KindQuote:
					markers = ">"
				case markdown.KindItem:
					markers = "-+*0123456789"
				}
				if markers != "" && (b.Start == len(content) || !strings.ContainsRune(markers, rune(content[b.Start]))) {
					t.Fatalf("block %+v does not start at its marker", *b)
				}
				check(b.Start, b.End, b.Children)
				start = b.End
			}
		}
		check(0, len(content), doc.Blocks)
		if doc.FrontMatter != nil {
			if _, problem := markdown.ParseYAML(doc.FrontMatter.Content, 2, "front matter"); problem != nil && problem.Line < 2 {
				t.Fatalf("problem %+v is above the front matter", *problem)
			}
		}
	})
}
