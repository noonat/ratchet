package markdown

import (
	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// The priority goldmark gives its table transformer.
const tablePriority = 200

// parse returns goldmark's tree of the body, and the fenced blocks that have a
// closing line. goldmark's table extension is added part by part, so that its
// transformer can be wrapped.
func parse(body []byte) (ast.Node, map[ast.Node]struct{}) {
	closed := map[ast.Node]struct{}{}
	blockParsers := parser.DefaultBlockParsers()
	for i, v := range blockParsers {
		switch v.Value {
		case parser.NewListParser():
			blockParsers[i].Value = lists{BlockParser: parser.NewListParser()}
		case parser.NewFencedCodeBlockParser():
			blockParsers[i].Value = fencedBlocks{BlockParser: parser.NewFencedCodeBlockParser(), closed: closed}
		}
	}
	transformers := append(
		parser.DefaultParagraphTransformers(),
		util.Prioritized(tables{ParagraphTransformer: extension.NewTableParagraphTransformer()}, tablePriority),
	)
	md := goldmark.New(
		goldmark.WithParser(parser.NewParser(
			parser.WithBlockParsers(blockParsers...),
			parser.WithInlineParsers(parser.DefaultInlineParsers()...),
			parser.WithParagraphTransformers(transformers...),
			parser.WithASTTransformers(util.Prioritized(extension.NewTableASTTransformer(), 0)),
		)),
		goldmark.WithExtensions(extension.Strikethrough),
	)
	return md.Parser().Parse(text.NewReader(body)), closed
}

// fencedBlocks is goldmark's parser of fenced blocks, noting each that ends at
// a closing line. The others end where the file or a list or a quote does, and
// goldmark's tree does not say which happened.
type fencedBlocks struct {
	parser.BlockParser
	closed map[ast.Node]struct{}
}

// Continue returns Close for a closing line and for nothing else.
func (f fencedBlocks) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	state := f.BlockParser.Continue(node, reader, pc)
	if state&parser.Close != 0 {
		f.closed[node] = struct{}{}
	}
	return state
}

// lists is goldmark's list parser with two corrections, both cases in which
// goldmark closes a list although the line belongs to its last item:
//
//   - a marker of another kind that is indented into an empty item, so that
//     "- \n  1. a" gave two sibling lists;
//   - content of an item after a blank line that follows an empty nested item,
//     because goldmark keeps one flag for that across every level. The content
//     became indented code, and a todo in it was lost.
type lists struct {
	parser.BlockParser
}

func (l lists) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	line, segment := reader.PeekLine()
	if item, ok := node.LastChild().(*ast.ListItem); ok && !util.IsBlank(line) {
		width, _ := util.IndentWidth(line, reader.LineOffset())
		// An item that starts with a blank line holds nothing (CommonMark
		// 5.2), so an empty one takes only the line right after its marker.
		if width >= item.Offset && (item.ChildCount() > 0 ||
			bytes.Count(reader.Source()[item.Pos():segment.Start], []byte("\n")) == 1) {
			return parser.Continue | parser.HasChildren
		}
	}
	return l.BlockParser.Continue(node, reader, pc)
}

// tables is goldmark's table transformer, held back from a paragraph whose
// delimiter row is a lazy continuation line. GitHub makes no table of one, and
// goldmark turned "- [ ] a\n--" into a table with the todo as its header.
type tables struct {
	parser.ParagraphTransformer
}

func (t tables) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	source, lines := reader.Source(), node.Lines()
	for i := 1; i < lines.Len(); i++ {
		line := lines.At(i)
		if delimiterRow(line.Value(source)) && lazy(node, source, line.TrimLeftSpace(source).Start) {
			return
		}
	}
	t.ParagraphTransformer.Transform(node, reader, pc)
}

func delimiterRow(line []byte) bool {
	return bytes.ContainsRune(line, '-') && len(bytes.Trim(line, "|:- \t\n")) == 0
}

// lazy reports whether the line whose text starts at first lacks a marker or
// the indentation of a quote or item that holds the node.
func lazy(node ast.Node, source []byte, first int) bool {
	column := func(n int) int { return n - bytes.LastIndexByte(source[:n], '\n') - 1 }
	prefix := source[first-column(first) : first]
	quotes, item := 0, ast.Node(nil)
	for n := node.Parent(); n != nil; n = n.Parent() {
		switch n.Kind() {
		case ast.KindBlockquote:
			quotes++
		case ast.KindListItem:
			if item == nil && quotes == 0 {
				item = n
			}
		}
	}
	if bytes.Count(prefix, []byte(">")) < quotes {
		return true
	}
	if item == nil {
		return false
	}
	// An item's content starts after its marker and up to 4 spaces, or after
	// one space when there are more or the rest of the line is blank.
	rest := source[item.Pos():]
	n := marker(rest)
	spaces := len(rest[n:]) - len(bytes.TrimLeft(rest[n:], " "))
	if spaces > 4 || n+spaces >= len(rest) || rest[n+spaces] == '\n' {
		spaces = 1
	}
	// Both columns are counted from the end of their own line's quote markers,
	// which lines can write with different spacing.
	indent := func(n int) int {
		before := source[n-column(n) : n]
		if quote := bytes.LastIndexByte(before, '>'); quote >= 0 {
			before = bytes.TrimPrefix(before[quote+1:], []byte(" "))
		}
		return len(before)
	}
	return indent(first) < indent(item.Pos())+n+spaces
}
