package markdown

import (
	"bytes"
	"slices"
	"strings"

	"github.com/yuin/goldmark/text"
)

// CommonMark reads the indentation and the markers of a line by columns, with
// tab stops of 4. goldmark gets several of those columns wrong: it reads no
// list marker after a tab that a container has not used up, so "- a\n  \t- b"
// lost the nested item and its checkbox. goldmark is therefore given a copy in
// which those tabs are the spaces they stand for, and every piece of text is
// read from the bytes before that.

// expansion is one tab that was replaced by spaces.
type expansion struct {
	// at is where its spaces start in the expanded text, and width how many
	// there are.
	at    int
	width int
	// extra is how many bytes the expansions before this one added.
	extra int
}

type expansions []expansion

// expandTabs replaces each tab among the blanks and markers that start a line.
func expandTabs(body []byte) ([]byte, expansions) {
	out := make([]byte, 0, len(body))
	var tabs expansions
	extra := 0
	for line := range bytes.Lines(body) {
		column, i := 0, 0
		for i < len(line) {
			if line[i] == '\t' {
				width := 4 - column%4
				tabs = append(tabs, expansion{at: len(out), width: width, extra: extra})
				extra += width - 1
				out = append(out, "    "[:width]...)
				column += width
				i++
				continue
			}
			n := 1
			if line[i] != ' ' {
				n = marker(line[i:])
			}
			if n == 0 {
				break
			}
			out = append(out, line[i:i+n]...)
			column += n
			i += n
		}
		out = append(out, line[i:]...)
	}
	return out, tabs
}

// marker returns the length of the quote or list marker that starts the line,
// and 0 for none.
func marker(line []byte) int {
	if line[0] == '>' {
		return 1
	}
	n := 0
	for n < len(line) && n < 9 && line[n] >= '0' && line[n] <= '9' {
		n++
	}
	switch {
	case n == 0 && strings.IndexByte("-+*", line[0]) >= 0:
		n = 1
	case n > 0 && n < len(line) && (line[n] == '.' || line[n] == ')'):
		n++
	default:
		return 0
	}
	if n < len(line) && line[n] != ' ' && line[n] != '\t' && line[n] != '\n' {
		return 0
	}
	return n
}

// before returns the offset before expansion of an offset in the expanded
// text. For one inside a tab's spaces it returns the tab's, and how many of the
// spaces are before the offset.
func (t expansions) before(offset int) (int, int) {
	i, found := slices.BinarySearchFunc(t, offset, func(e expansion, n int) int { return e.at - n })
	if !found {
		i--
	}
	if i < 0 {
		return offset, 0
	}
	e := t[i]
	if offset < e.at+e.width {
		return e.at - e.extra, offset - e.at
	}
	return offset - e.extra - e.width + 1, 0
}

// width returns the number of spaces of the tab at an offset before expansion.
func (t expansions) width(offset int) int {
	i, _ := slices.BinarySearchFunc(t, offset, func(e expansion, n int) int { return e.at - e.extra - n })
	return t[i].width
}

// value returns the text of a segment of the expanded body, read from the body
// before expansion. The part of a tab that a list or a quote leaves of it is
// spaces, as CommonMark says.
func (c converter) value(s text.Segment) string {
	start, used := c.tabs.before(s.Start)
	stop, part := c.tabs.before(s.Stop)
	pad := s.Padding
	if used > 0 {
		if start == stop {
			return strings.Repeat(" ", pad+part-used)
		}
		pad += c.tabs.width(start) - used
		start++
	}
	if part > 0 {
		stop++
	}
	// A line feed that goldmark would add for a segment at the end of the file
	// is left out, as every line is returned without one.
	return strings.Repeat(" ", pad) + string(c.plain[start:stop])
}
