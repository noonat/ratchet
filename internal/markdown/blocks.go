package markdown

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Kind is the kind of a block.
type Kind int

const (
	KindParagraph Kind = iota + 1
	KindHeading
	KindList
	KindItem
	KindQuote
	KindFencedCode
	KindIndentedCode
	KindHTML
	KindBreak
	KindTable
	KindRow
	KindCell
	// KindLinkDefinition is a link reference definition, which renders as
	// nothing.
	KindLinkDefinition
)

// Align is the alignment of a table's column.
type Align int

const (
	AlignNone Align = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// Block is a block of the document.
type Block struct {
	// Kind identifies the Markdown construct represented by the block.
	Kind Kind
	// Depth is the number of list items and block quotes the block is inside.
	Depth int
	// Start is the byte offset of the first marker, or of the leading
	// indentation for an HTML block or indented code. For a table cell, Start
	// points to its text, or to the end of the row if the cell is omitted.
	Start int
	// End is the exclusive byte offset of the block, before its last line
	// ending. For a table cell, End bounds its text and equals Start if the
	// cell is omitted.
	End int
	// Line is the line of Start.
	Line int
	// Level is a heading's, from 1 to 6.
	Level int
	// Ordered reports whether the block is a numbered list.
	Ordered bool
	// First is the first marker's number in an ordered list.
	First int
	// Align holds a table's columns.
	Align []Align
	// Info is a fenced block's info string.
	Info string
	// Closed reports a fenced block that has a closing line, and an HTML block
	// that has its end marker or needs none. Without it, the content is
	// whatever came before the end of the file, or of the list or quote around
	// the block.
	Closed bool
	// Lines holds the lines of a block's own text, without the markers and
	// indentation of the blocks around it. Lists, items, quotes, tables, rows
	// and breaks have none, and a code block's are its content.
	Lines []TextLine
	// Inline is the parsed text of a paragraph, a heading or a cell.
	Inline []Inline
	// Children are the blocks inside this one, in order. A table's are its
	// rows, the header first.
	Children []*Block
	// Excess holds the source text of the cells that a table's row has beyond
	// the header's, which are no children of it, without the pipes between
	// them. They are not shown.
	Excess []string
}

// TextLine is one line of a block's text.
type TextLine struct {
	// Start is the byte offset where the line's text begins.
	Start int
	// End is the exclusive byte offset of the line's text, before its line
	// ending.
	End int
	// Text is the line without its ending. A tab that a list or a quote cuts
	// in two is given as spaces, so Text can be longer than the range.
	Text string
}

// Content returns the block's lines, each ended by a line feed.
func (b *Block) Content() string {
	var out strings.Builder
	for _, line := range b.Lines {
		out.WriteString(line.Text)
		out.WriteByte('\n')
	}
	return out.String()
}

// converter turns goldmark's tree of the body into blocks. Its offsets are
// into body, the expanded copy of plain, which starts at base in the source's
// text.
type converter struct {
	doc   *Document
	src   source
	plain []byte
	body  []byte
	tabs  expansions
	base  int
	// closed holds the fenced blocks that have a closing line.
	closed map[ast.Node]struct{}
}

func blocks(d *Document, s source, base int) []*Block {
	plain := s.text[base:]
	body, tabs := expandTabs(plain)
	root, closed := parse(body)
	c := converter{doc: d, src: s, plain: plain, body: body, tabs: tabs, base: base, closed: closed}
	return c.children(root, len(body), 0, 0)
}

// offset returns the content's offset for an offset in body.
func (c converter) offset(n int) int {
	before, _ := c.tabs.before(n)
	return c.src.original(c.base + before)
}

// offsetAfter is offset for one end of a line's text, which starts and ends
// after a tab that a list or a quote has used part of.
func (c converter) offsetAfter(n int) int {
	before, part := c.tabs.before(n)
	if part > 0 {
		before++
	}
	return c.src.original(c.base + before)
}

// children converts the blocks inside parent. goldmark records where a block
// starts and not where it ends, so each one is bounded by the start of the next,
// and the last by limit, where the next block outside parent starts. depth
// counts the list items and quotes around the children, and quotes the quotes
// among them.
func (c converter) children(parent ast.Node, limit, depth, quotes int) []*Block {
	var out []*Block
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		next := limit
		if s := n.NextSibling(); s != nil && s.Pos() >= 0 {
			next = s.Pos()
		}
		out = append(out, c.block(n, next, depth, quotes))
	}
	return out
}

func (c converter) block(n ast.Node, limit, depth, quotes int) *Block {
	b := &Block{Depth: depth}
	start := n.Pos()
	inDepth, inQuotes := depth, quotes
	switch v := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		b.Kind = KindParagraph
	case *ast.Heading:
		b.Kind, b.Level = KindHeading, v.Level
	case *ast.List:
		b.Kind, b.Ordered = KindList, v.IsOrdered()
		if b.Ordered {
			b.First = v.Start
		}
	case *ast.ListItem:
		b.Kind = KindItem
		inDepth++
	case *ast.Blockquote:
		b.Kind = KindQuote
		inDepth++
		inQuotes++
	case *ast.FencedCodeBlock:
		b.Kind = KindFencedCode
		_, b.Closed = c.closed[n]
		if v.Info != nil {
			b.Info = resolve(strings.TrimSpace(c.value(v.Info.Segment)))
		}
	case *ast.CodeBlock:
		b.Kind = KindIndentedCode
	case *ast.HTMLBlock:
		b.Kind, b.Closed = KindHTML, c.htmlClosed(v)
	case *ast.ThematicBreak:
		b.Kind = KindBreak
	case *ast.LinkReferenceDefinition:
		b.Kind = KindLinkDefinition
	case *extast.Table:
		b.Kind = KindTable
		for _, a := range v.Alignments {
			b.Align = append(b.Align, alignment(a))
		}
	case *extast.TableHeader, *extast.TableRow:
		b.Kind = KindRow
	case *extast.TableCell:
		b.Kind = KindCell
	}
	b.Lines = c.lines(n)
	// The lines of an HTML block and of indented code can start with spaces
	// that are before the block's position.
	if s := segments(n); len(s) > 0 {
		start = min(start, s[0].Start)
	}

	var end int
	switch b.Kind {
	case KindRow:
		// The line under the header row is the table's, not the row's.
		end = c.lineEnd(start)
		for cell := n.FirstChild(); cell != nil; cell = cell.NextSibling() {
			b.Children = append(b.Children, c.cell(cell, end, depth))
		}
		// goldmark gives a cell that the row leaves out no line, and a row
		// that has one of those has nothing beyond its cells.
		if last := n.LastChild().Lines(); last.Len() > 0 {
			b.Excess = excessCells(c.body[last.At(last.Len()-1).Stop:end])
		}
	default:
		b.Children = c.blockChildren(n, limit, inDepth, inQuotes)
		end = c.trim(start, limit, quotes)
	}
	// A code block that is never closed can end in blank lines.
	if len(b.Lines) > 0 {
		end = max(end, c.lineSegmentEnd(n))
	}

	if b.Kind == KindParagraph || b.Kind == KindHeading {
		b.Inline = c.inline(n)
	}
	b.Start, b.End = c.offset(start), c.offset(end)
	// A child that ends in blank lines ends its parent too.
	if len(b.Children) > 0 {
		b.End = max(b.End, b.Children[len(b.Children)-1].End)
	}
	b.Line = c.doc.Line(b.Start)
	return b
}

// excessCells returns the text of the cells that goldmark drops from a row,
// given what follows the text of the last cell that it keeps. Only blanks and
// that cell's closing pipe are before them. The cells are not counted from the
// start of the line, which would have to agree with goldmark on every byte that
// it trims: text was lost where it trimmed less than a second count did.
func excessCells(rest []byte) []string {
	pipe := bytes.IndexByte(rest, '|')
	if pipe < 0 {
		return nil
	}
	// These are the blanks that goldmark trims from the end of a row.
	line := bytes.TrimRight(rest[pipe+1:], " \t\r\n")
	var found []string
	for start := 0; start < len(line); {
		end := start
		for end < len(line) && (line[end] != '|' || end > 0 && line[end-1] == '\\') {
			end++
		}
		found = append(found, string(line[start:end]))
		start = end + 1
	}
	return found
}

// blockChildren is children for a block whose children may be inline, which a
// paragraph's and a heading's are.
func (c converter) blockChildren(n ast.Node, limit, depth, quotes int) []*Block {
	if first := n.FirstChild(); first == nil || first.Type() != ast.TypeBlock {
		return nil
	}
	return c.children(n, limit, depth, quotes)
}

// cell converts a table cell. goldmark gives a cell that the row leaves out no
// position.
func (c converter) cell(n ast.Node, rowEnd, depth int) *Block {
	// A cell's position is that of the space after its pipe, and its range is
	// that of its text.
	start, end := rowEnd, rowEnd
	if s := segments(n); len(s) > 0 {
		start, end = s[0].Start, c.segmentEnd(s[0])
	} else if n.Pos() >= 0 {
		start, end = n.Pos(), n.Pos()
	}
	b := &Block{Kind: KindCell, Depth: depth, Lines: c.lines(n), Inline: c.inline(n)}
	b.Start, b.End = c.offset(start), c.offset(end)
	b.Line = c.doc.Line(b.Start)
	return b
}

func alignment(a extast.Alignment) Align {
	switch a {
	case extast.AlignLeft:
		return AlignLeft
	case extast.AlignCenter:
		return AlignCenter
	case extast.AlignRight:
		return AlignRight
	case extast.AlignNone:
	}
	return AlignNone
}

// htmlEnds matches the end marker of each kind of HTML block that needs one.
// The other kinds end at a blank line.
var htmlEnds = map[ast.HTMLBlockType]*regexp.Regexp{
	ast.HTMLBlockType1: regexp.MustCompile(`(?i)</(script|pre|style|textarea)>`),
	ast.HTMLBlockType2: regexp.MustCompile(`-->`),
	ast.HTMLBlockType3: regexp.MustCompile(`\?>`),
	ast.HTMLBlockType4: regexp.MustCompile(`>`),
	ast.HTMLBlockType5: regexp.MustCompile(`\]\]>`),
}

// htmlClosed looks for the end marker in the block's lines, the first one
// included, because goldmark records no closing line for a marker on it.
func (c converter) htmlClosed(n *ast.HTMLBlock) bool {
	end, needed := htmlEnds[n.HTMLBlockType]
	return !needed || slices.ContainsFunc(segments(n), func(s text.Segment) bool {
		return end.MatchString(c.value(s))
	})
}

// segments returns a block's lines. An HTML block keeps the line that closes it
// apart from the others.
func segments(n ast.Node) []text.Segment {
	lines := n.Lines()
	var out []text.Segment
	for i := range lines.Len() {
		out = append(out, lines.At(i))
	}
	if h, ok := n.(*ast.HTMLBlock); ok && h.HasClosure() {
		out = append(out, h.ClosureLine)
	}
	return out
}

func (c converter) lines(n ast.Node) []TextLine {
	var out []TextLine
	for _, s := range segments(n) {
		out = append(out, TextLine{
			Start: c.offsetAfter(s.Start),
			End:   c.offsetAfter(c.segmentEnd(s)),
			Text:  strings.TrimSuffix(c.value(s), "\n"),
		})
	}
	return out
}

// segmentEnd is where a line's segment ends, without the line ending.
func (c converter) segmentEnd(s text.Segment) int {
	if s.Stop > s.Start && c.body[s.Stop-1] == '\n' {
		return s.Stop - 1
	}
	return s.Stop
}

func (c converter) lineSegmentEnd(n ast.Node) int {
	s := segments(n)
	if len(s) == 0 {
		return 0
	}
	return c.segmentEnd(s[len(s)-1])
}

func (c converter) lineStart(n int) int {
	return bytes.LastIndexByte(c.body[:n], '\n') + 1
}

func (c converter) lineEnd(n int) int {
	if i := bytes.IndexByte(c.body[n:], '\n'); i >= 0 {
		return n + i
	}
	return len(c.body)
}

// trim returns the end of the last line before limit that belongs to the block
// that starts at start. Blank lines do not, and inside a quote neither do lines
// that hold only the quote's markers. The block's first line always does.
// limit is above start.
func (c converter) trim(start, limit, quotes int) int {
	blank := " \t\n"
	if quotes > 0 {
		blank += ">"
	}
	end := limit
	for {
		if c.body[end-1] == '\n' {
			end--
		}
		line := c.lineStart(end)
		if line <= start || len(bytes.Trim(c.body[line:end], blank)) > 0 {
			return end
		}
		end = line
	}
}
