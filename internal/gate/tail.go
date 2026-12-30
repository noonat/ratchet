package gate

import (
	"fmt"
	"slices"
	"strings"
)

// The output of a failed command that goes back to the worker (GATE-4).
const (
	tailLines = 200
	tailBytes = 16 * 1024
)

// tail keeps the end of a command's output. It holds no color sequences: a
// worker reads it as text, and a cut must not fall inside one.
type tail struct {
	lines []tailLine
	// size is the bytes of the lines, with one for each line's ending.
	size int
	// dropped is how many lines are no longer held.
	dropped int
}

type tailLine struct {
	stream Stream
	text   string
	// cut is set when the start of the line is gone.
	cut bool
}

// add appends a line. A line that continues an earlier one, which was split for
// delivery, is joined to it again, so that lines are counted and cut as the
// command wrote them.
func (t *tail) add(stream Stream, text string, continued bool) {
	line := tailLine{stream: stream, text: everyColorSequence.ReplaceAllString(text, "")}
	if continued {
		found := false
		for i, earlier := range slices.Backward(t.lines) {
			if earlier.stream == stream {
				line.text, line.cut = earlier.text+line.text, earlier.cut
				t.size -= len(earlier.text) + 1
				t.lines = slices.Delete(t.lines, i, i+1)
				found = true
				break
			}
		}
		// The other stream's lines pushed the start of this line out. It was
		// counted as a line that was cut, but its end is held again.
		if !found {
			line.cut = true
			t.dropped--
		}
	}
	if len(line.text) > tailBytes {
		at := len(line.text) - tailBytes
		// A character that the cut falls in is left out whole.
		if start := runeStart(line.text, at); start < at {
			for at++; at < len(line.text) && runeStart(line.text, at) != at; {
				at++
			}
		}
		line.text, line.cut = strings.Clone(line.text[at:]), true
	}
	t.lines = append(t.lines, line)
	t.size += len(line.text) + 1
	// The last line stays, though its ending puts it over the limit.
	for len(t.lines) > 1 && (len(t.lines) > tailLines || t.size > tailBytes) {
		t.size -= len(t.lines[0].text) + 1
		t.lines = shift(t.lines)
		t.dropped++
	}
}

// String returns the lines, after a line that says what was cut.
func (t *tail) String() string {
	var b strings.Builder
	switch {
	case t.dropped == 1:
		b.WriteString("[1 earlier line cut]\n")
	case t.dropped > 1:
		fmt.Fprintf(&b, "[%d earlier lines cut]\n", t.dropped)
	}
	for _, line := range t.lines {
		if line.cut {
			b.WriteString("[the start of a long line cut]\n")
		}
		b.WriteString(line.text)
		b.WriteString("\n")
	}
	return b.String()
}
