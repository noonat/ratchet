// Package markdown reads a plan's bytes as CommonMark with GitHub's tables and
// strikethrough (FMT-4), and reads the YAML of its front matter and fenced
// blocks as checked nodes (ENG-5). It is the only package that imports goldmark
// or yaml (ENG-4).
//
// Every offset is a byte offset into the content as it was passed in, and every
// line number counts from 1.
package markdown

import (
	"bytes"
	"slices"
	"strings"
)

// Document is a parsed file.
type Document struct {
	// FrontMatter is nil for a file that has none.
	FrontMatter *FrontMatter
	// Unclosed reports a first line of --- with no second one, so the file has
	// no front matter and the line is read as Markdown.
	Unclosed bool
	// Opening holds, for an unclosed file, the lines after its first one up to
	// the first blank line, each ended by a line feed.
	Opening string
	// Blocks holds the top-level blocks after the front matter.
	Blocks []*Block
	// FenceLines are the lines of the body that would open a fenced block,
	// after blanks and the markers of lists and quotes, whether or not the
	// parser reads them as one.
	FenceLines []FenceLine
	// Lines are the lines of the body that hold more than blanks and the
	// markers of lists and quotes, whatever the parser reads them as.
	Lines []BodyLine

	lineStarts []int
}

// FenceLine is a line that would open a fenced block.
type FenceLine struct {
	// Line is the file line that contains the fence marker.
	Line int
	// Char is the fence marker byte, either ` or ~.
	Char byte
	// Length is the number of consecutive marker bytes that open the fence.
	Length int
	// Info is the info string, as Block.Info gives it.
	Info string
}

// BodyLine is a line of the body.
type BodyLine struct {
	// Line is the line number in the original file.
	Line int
	// Text is the line without its ending, and without the blanks and the
	// markers of lists and quotes that start it.
	Text string
}

// FrontMatter is the YAML between two --- lines at the start of a file.
type FrontMatter struct {
	// Start is the byte offset of the opening --- marker.
	Start int
	// End is the exclusive byte offset of the closing --- line, before its
	// line ending.
	End int
	// Content is the lines between them, each ended by a line feed. Its first
	// line is line 2 of the file.
	Content string
}

// Line returns the line that holds the offset.
func (d *Document) Line(offset int) int {
	line, found := slices.BinarySearch(d.lineStarts, offset)
	if found {
		line++
	}
	return line
}

// source is a copy of the content in which every line ends with a line feed,
// with the way back from its offsets to the content's.
type source struct {
	text []byte
	// bom is the length of the byte order mark that text leaves out.
	bom int
	// dropped holds the offset in text of each line feed that was a carriage
	// return and a line feed.
	dropped []int
}

var byteOrderMarkPrefix = []byte("\ufeff")

// normalize gives goldmark one kind of line ending. It reads a lone carriage
// return as a line ending only in some places.
func normalize(content []byte) source {
	var s source
	// goldmark reads a byte order mark as text, which would hide front matter
	// or a heading on the first line.
	if rest, ok := bytes.CutPrefix(content, byteOrderMarkPrefix); ok {
		content, s.bom = rest, len(byteOrderMarkPrefix)
	}
	s.text = make([]byte, 0, len(content))
	for i := 0; i < len(content); i++ {
		c := content[i]
		if c == '\r' {
			c = '\n'
			if i+1 < len(content) && content[i+1] == '\n' {
				s.dropped = append(s.dropped, len(s.text))
				i++
			}
		}
		s.text = append(s.text, c)
	}
	return s
}

// original returns the content's offset for an offset in text. A CRLF line
// feed maps to its carriage return, so that a range that ends before a line
// ending leaves out both bytes.
func (s source) original(offset int) int {
	before, _ := slices.BinarySearch(s.dropped, offset)
	return s.bom + offset + before
}

// Parse reads the content of a file.
func Parse(content []byte) *Document {
	s := normalize(content)
	d := &Document{lineStarts: []int{0}}
	for i, c := range s.text {
		if c == '\n' {
			d.lineStarts = append(d.lineStarts, s.original(i+1))
		}
	}
	body := 0
	switch matter, end, found := frontMatter(s.text); found {
	case fencesClosed:
		d.FrontMatter = &FrontMatter{Start: s.original(0), End: s.original(end), Content: matter}
		body = min(end+1, len(s.text))
	case fencesUnclosed:
		d.Unclosed, d.Opening = true, matter
	case fencesNone:
	}
	d.Blocks = blocks(d, s, body)
	d.FenceLines, d.Lines = readLines(d, s, body)
	return d
}

// readLines reads the body line by line, without the parser's blocks.
func readLines(d *Document, s source, body int) (fenced []FenceLine, lines []BodyLine) {
	offset := body
	for line := range strings.Lines(string(s.text[body:])) {
		number := d.Line(s.original(offset))
		offset += len(line)
		text := unmarked(strings.TrimSuffix(line, "\n"))
		if text == "" {
			continue
		}
		lines = append(lines, BodyLine{Line: number, Text: text})
		if f, ok := fenceAt(text); ok {
			f.Line = number
			fenced = append(fenced, f)
		}
	}
	return fenced, lines
}

// unmarked returns the line without the blanks and the markers of lists and
// quotes that start it.
func unmarked(line string) string {
	for {
		line = strings.TrimLeft(line, " \t")
		if line == "" {
			return ""
		}
		n := marker([]byte(line))
		if n == 0 {
			return line
		}
		line = line[n:]
	}
}

// ContentFence reads a line of a fenced block's content as one that opens a
// fence whose closing line could end that block: indented up to 3 spaces, with
// or without list markers, since an item's later lines are only indented. A
// quote's closing line keeps its > and ends no block around it, and neither
// does one indented 4 spaces.
func ContentFence(line string) (FenceLine, bool) {
	rest := strings.TrimLeft(line, " ")
	if len(line)-len(rest) > 3 {
		return FenceLine{}, false
	}
	for rest != "" && rest[0] != '>' {
		n := marker([]byte(rest))
		if n == 0 {
			return fenceAt(rest)
		}
		rest = strings.TrimLeft(rest[n:], " ")
	}
	return FenceLine{}, false
}

// fenceAt reads the fence that starts the text.
func fenceAt(line string) (FenceLine, bool) {
	f := FenceLine{Char: line[0]}
	if f.Char != '`' && f.Char != '~' {
		return FenceLine{}, false
	}
	for f.Length < len(line) && line[f.Length] == f.Char {
		f.Length++
	}
	info := strings.TrimSpace(line[f.Length:])
	// A ` after a fence of them makes the line a code span.
	if f.Length < 3 || f.Char == '`' && strings.Contains(info, "`") {
		return FenceLine{}, false
	}
	f.Info = resolve(info)
	return f, true
}

type fences int

const (
	fencesNone fences = iota
	fencesUnclosed
	fencesClosed
)

// frontMatter looks for the two --- lines at the start of the text. When there
// are both, it returns the lines between them and where the second one ends.
// With the first alone, it returns the lines after it up to a blank one.
func frontMatter(text []byte) (matter string, end int, found fences) {
	first, rest, _ := strings.Cut(string(text), "\n")
	if !isFence(first) {
		return "", 0, fencesNone
	}
	start := len(first) + 1
	offset := start
	for line := range strings.Lines(rest) {
		bare := strings.TrimSuffix(line, "\n")
		if isFence(bare) {
			return string(text[start:offset]), offset + len(bare), fencesClosed
		}
		offset += len(line)
	}
	var opening strings.Builder
	for line := range strings.Lines(rest) {
		bare := strings.TrimSuffix(line, "\n")
		if strings.TrimSpace(bare) == "" {
			break
		}
		opening.WriteString(bare + "\n")
	}
	return opening.String(), 0, fencesUnclosed
}

func isFence(line string) bool {
	return strings.TrimRight(line, " \t") == "---"
}
