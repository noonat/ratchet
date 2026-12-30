package markdown

import (
	"reflect"
	"testing"
)

// The cells that a row has beyond the header's are split as goldmark splits a
// row.
func TestTheCellsBeyondATablesHeader(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		row  string
		want []string
	}{
		{
			row:  "| a |",
			want: nil,
		},
		{
			row:  "| a |  ",
			want: nil,
		},
		{
			row:  "| a",
			want: nil,
		},
		{
			row:  "a",
			want: nil,
		},
		{
			row:  "  | a | b |",
			want: []string{" b "},
		},
		{
			row:  "| a | b | c |\t",
			want: []string{" b ", " c "},
		},
		{
			row:  "a|b",
			want: []string{"b"},
		},
		{
			row:  `| a\|b | c\|`,
			want: []string{` c\|`},
		},
		{
			row:  "| a | |",
			want: []string{" "},
		},
	} {
		for _, prefix := range []string{"", "> "} {
			doc := Parse([]byte(prefix + "| h |\n" + prefix + "|---|\n" + prefix + c.row + "\n"))
			table := doc.Blocks[0]
			if prefix != "" {
				table = table.Children[0]
			}
			if table.Kind != KindTable || len(table.Children) != 2 {
				t.Fatalf("%q: not a table of two rows", c.row)
			}
			if got := table.Children[1].Excess; !reflect.DeepEqual(got, c.want) {
				t.Errorf("%q: %q, want %q", prefix+c.row, got, c.want)
			}
		}
	}
}
