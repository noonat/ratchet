package plan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/markdown"
)

// SectionKind is what a level-2 section is (FMT-5).
type SectionKind int

const (
	// SectionKindProse has no todo, and no rule about steps applies to it.
	SectionKindProse SectionKind = iota + 1
	// SectionKindStep has at least one todo.
	SectionKindStep
	// SectionKindDecisions is the section of that name, which is never a step.
	SectionKindDecisions
)

// Section is a level-2 heading and what follows it up to the next one.
type Section struct {
	// Kind distinguishes steps, prose, and the Decisions section.
	Kind SectionKind
	// ID is a step's (ID-3).
	ID string
	// Title is the heading's text without markup, on one line.
	Title string
	// Line is the line of the heading.
	Line int
	// Todos are a step's, in the order of the file, nested ones included.
	Todos []Todo
	// Errors are those of a step's blocks, each of which makes its gate unknown.
	Errors []Problem

	// block is read through Plan.Block, which looks at the errors first.
	block Block
}

// State is a todo's state (FMT-6).
type State int

const (
	StateOpen State = iota + 1
	StateInProgress
	StateDone
	StateSkipped
)

// marks holds the state of each mark that a checkbox can have.
var marks = map[string]State{" ": StateOpen, "/": StateInProgress, "x": StateDone, "X": StateDone, "-": StateSkipped}

// Todo is a list item with a checkbox.
type Todo struct {
	// ID is the todo's (ID-3).
	ID string
	// State is the state represented by the checkbox mark.
	State State
	// Text is the item's first block without its checkbox and its markup, on
	// one line.
	Text string
	// Lines are the text as the file breaks it, for display.
	Lines []string
	// Line is the line of the checkbox.
	Line int
	// Mark is the offset of the mark in the content.
	Mark int
}

// Steps returns the sections that are steps, in order.
func (p *Plan) Steps() []Section {
	var steps []Section
	for _, s := range p.Sections {
		if s.Kind == SectionKindStep {
			steps = append(steps, s)
		}
	}
	return steps
}

// checkbox is a list item that starts with a mark in brackets, or with what
// was meant as one.
type checkbox struct {
	mark  string
	block *markdown.Block
	// spaced reports a space or a tab after the brackets, which a todo needs.
	spaced bool
	// inside names the block, other than a paragraph, that the item starts
	// with and whose text starts with the brackets.
	inside string
	// defined is set when a link definition comes before the brackets in the
	// item. The task list extension draws no checkbox there.
	defined bool
}

// checkboxes returns those of the block and of everything in it, in order. A
// quote's are not the plan's (FMT-6).
func checkboxes(b *markdown.Block) []checkbox {
	if b.Kind == markdown.KindQuote {
		return nil
	}
	var found []checkbox
	// Quotes aside, only a list item holds one of these as its first block.
	if box, ok := itemCheckbox(b); ok {
		found = append(found, box)
	}
	for _, child := range b.Children {
		found = append(found, checkboxes(child)...)
	}
	return found
}

// itemCheckbox returns the checkbox that b starts with, when b is a list item.
func itemCheckbox(b *markdown.Block) (checkbox, bool) {
	if b.Kind != markdown.KindItem {
		return checkbox{}, false
	}
	// A definition renders as nothing, so what follows one looks like the
	// start of the item.
	first := slices.IndexFunc(b.Children, func(c *markdown.Block) bool { return c.Kind != markdown.KindLinkDefinition })
	if first < 0 {
		return checkbox{}, false
	}
	box, ok := firstCheckbox(b.Children[first])
	box.defined = first > 0
	return box, ok
}

// firstCheckbox reads the checkbox at the start of an item's first block. A
// line of dashes under a todo makes it a heading or a table, which would
// otherwise leave it untracked silently.
func firstCheckbox(b *markdown.Block) (checkbox, bool) {
	switch b.Kind {
	case markdown.KindParagraph:
		return readCheckbox(b)
	case markdown.KindHeading:
		box, ok := readCheckbox(b)
		box.inside = "heading"
		return box, ok
	case markdown.KindTable:
		box, ok := readCheckbox(b.Children[0].Children[0])
		box.inside = "table"
		return box, ok
	case markdown.KindList, markdown.KindItem, markdown.KindQuote, markdown.KindFencedCode, markdown.KindIndentedCode,
		markdown.KindHTML, markdown.KindBreak, markdown.KindRow, markdown.KindCell, markdown.KindLinkDefinition:
	}
	return checkbox{}, false
}

// readCheckbox reads the mark from the block's first line, because goldmark
// reads [/] as a link that it then gives up on.
func readCheckbox(b *markdown.Block) (checkbox, bool) {
	if len(b.Lines) == 0 {
		return checkbox{}, false
	}
	rest, ok := strings.CutPrefix(b.Lines[0].Text, "[")
	if !ok {
		return checkbox{}, false
	}
	mark, after, ok := strings.Cut(rest, "]")
	next, _ := utf8.DecodeRuneInString(after)
	_, known := marks[mark]
	// A mark is one character, so brackets with at most one among their blanks
	// were meant as a checkbox. With text against them they were only when they
	// hold a mark and no (, [ or : follows, which make a link or a definition:
	// [x]text, but not [1]text or [x](url).
	against := after != "" && !unicode.IsSpace(next)
	if !ok || utf8.RuneCountInString(strings.TrimSpace(mark)) > 1 || against && (!known || strings.ContainsRune("([:", next)) {
		return checkbox{}, false
	}
	box := checkbox{mark: mark, block: b, spaced: next == ' ' || next == '\t'}
	// With a definition for the mark, [?] is a link and was meant as one.
	if (!known || !box.spaced) && linkAtStart(b) {
		return checkbox{}, false
	}
	return box, true
}

// linkAtStart reports a paragraph that starts with [ and renders it as a
// link's.
func linkAtStart(paragraph *markdown.Block) bool {
	return paragraph.Inline[0].Kind == markdown.InlineKindLink
}

// afterCheckbox returns the nodes of a todo's paragraph without its checkbox.
func afterCheckbox(box checkbox) []markdown.Inline {
	nodes := slices.Clone(box.block.Inline)
	// A reference definition for x makes [x] a link.
	if linkAtStart(box.block) {
		return nodes[1:]
	}
	nodes[0].Text = strings.TrimPrefix(nodes[0].Text, "["+box.mark+"]")
	return nodes
}

// render returns the text of the nodes as it is shown: a link's words, an
// image's description and no HTML.
func render(nodes []markdown.Inline) string {
	return renderBroken(nodes, ' ')
}

// brokenLines is the text of the nodes, one string for each line of the file
// that has any.
func brokenLines(nodes []markdown.Inline) []string {
	var lines []string
	for line := range strings.SplitSeq(renderBroken(nodes, '\n'), "\n") {
		if line = collapse(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// renderBroken is render with a break of its own for the end of a line.
func renderBroken(nodes []markdown.Inline, lineBreak byte) string {
	var out strings.Builder
	for _, n := range nodes {
		switch n.Kind {
		case markdown.InlineKindText, markdown.InlineKindCodeSpan:
			out.WriteString(n.Text)
		case markdown.InlineKindSoftBreak, markdown.InlineKindHardBreak:
			out.WriteByte(lineBreak)
		case markdown.InlineKindHTML:
		case markdown.InlineKindEmphasis, markdown.InlineKindStrong, markdown.InlineKindStrikethrough, markdown.InlineKindLink, markdown.InlineKindImage:
			out.WriteString(renderBroken(n.Children, lineBreak))
		}
	}
	return out.String()
}

// readBody reads the title, the sections with their todos and the step blocks
// from the top-level blocks. A heading inside a list or a quote opens no
// section.
func (p *Plan) readBody(blocks []*markdown.Block) {
	var section *Section
	decisions := 0
	var titles []*markdown.Block
	var fences []stepFence
	for _, b := range blocks {
		if b.Kind == markdown.KindHeading && b.Level == 1 {
			titles = append(titles, b)
		}
		if b.Kind == markdown.KindHeading && b.Level == 2 {
			p.Sections = append(p.Sections, Section{Kind: SectionKindProse, Title: collapse(render(b.Inline)), Line: b.Line})
			section = &p.Sections[len(p.Sections)-1]
			if section.Title == "Decisions" {
				section.Kind = SectionKindDecisions
				if decisions == 0 {
					decisions = b.Line
				} else {
					p.find(
						api.FindingCodeDecisionsRepeated,
						b.Line,
						fmt.Sprintf("a second Decisions section; the first is at line %d", decisions),
					)
				}
			}
		}
		for _, box := range checkboxes(b) {
			p.readTodo(section, box)
		}
		if section != nil && section.Kind != SectionKindDecisions {
			p.findSwallowed(b)
		}
		for _, fence := range stepFences(b) {
			fences = append(fences, stepFence{section: len(p.Sections) - 1, block: fence})
		}
	}
	p.readBlocks(fences)
	p.Title = title(titles, p.Steps())
}

// todoLine is a line that would be a todo where it was read as a list item.
var todoLine = regexp.MustCompile(`^[ \t]*(?:[-*+]|[0-9]{1,9}[.)])[ \t]+\[[ xX/-]\][ \t]`)

// verbatimElement is the start of an HTML block that only a closing tag ends.
var verbatimElement = regexp.MustCompile(`(?i)^[ \t]*<(pre|script|style|textarea)(?:[ \t>]|$)`)

// findSwallowed reports each line of an HTML block that would be a todo. The
// block that starts at a tag such as <details> runs to the next blank line, so
// a list right below the tag is HTML and gives no todo (FMT-6). What is inside a
// comment was left out on purpose.
func (p *Plan) findSwallowed(b *markdown.Block) {
	switch b.Kind {
	case markdown.KindHTML:
		advice := "put a blank line above the list"
		// The block of these elements runs to the closing tag, over blank lines.
		if m := verbatimElement.FindStringSubmatch(b.Lines[0].Text); m != nil {
			advice = "move the list out of the <" + strings.ToLower(m[1]) + "> element"
		}
		comment := false
		for i, line := range b.Lines {
			text := line.Text
			if !comment && todoLine.MatchString(text) {
				p.find(
					api.FindingCodeUnknownMark,
					b.Line+i,
					"this line is read as HTML, so it is not a todo; "+advice,
				)
			}
			// The last of the two says whether a comment is open after the line.
			if open, closed := strings.LastIndex(text, "<!--"), strings.LastIndex(text, "-->"); open != closed {
				comment = open > closed
			}
		}
	case markdown.KindList, markdown.KindItem:
		for _, child := range b.Children {
			p.findSwallowed(child)
		}
	case markdown.KindParagraph, markdown.KindHeading, markdown.KindTable, markdown.KindQuote, markdown.KindFencedCode,
		markdown.KindIndentedCode, markdown.KindBreak, markdown.KindRow, markdown.KindCell, markdown.KindLinkDefinition:
	}
}

func (p *Plan) readTodo(section *Section, box checkbox) {
	line := box.block.Line
	state, known := marks[box.mark]
	unknown := func(format string, args ...any) {
		p.find(api.FindingCodeUnknownMark, line, fmt.Sprintf(format, args...))
	}
	switch {
	// Items above the first section are ignored (FMT-5), and so are their
	// marks: none of them is counted.
	case section == nil:
	// Nothing in the Decisions section is a step or a todo (FMT-5), so a mark
	// there that is not a checkbox leaves nothing uncounted.
	case section.Kind == SectionKindDecisions:
		if known && box.spaced && box.inside == "" && !box.defined {
			p.find(api.FindingCodeCheckboxInDecisions, line, "a checkbox in the Decisions section is not a todo")
		}
	case box.defined:
		unknown("the list item starts with a link definition, so [%s] is not a todo", box.mark)
	case box.inside != "":
		unknown("the list item starts with a %s, not a paragraph, so [%s] is not a todo", box.inside, box.mark)
	case !known:
		unknown("[%s] is not a mark, so this is not a todo; the marks are [ ], [/], [x] and [-]", box.mark)
	case !box.spaced:
		unknown("[%s] is not followed by a space and the todo's text, so this is not a todo", box.mark)
	default:
		section.Kind = SectionKindStep
		section.Todos = append(section.Todos, Todo{
			State: state,
			Text:  collapse(render(afterCheckbox(box))),
			Lines: brokenLines(afterCheckbox(box)),
			Line:  line,
			Mark:  box.block.Lines[0].Start + len("["),
		})
	}
}

// title returns the text of the first level-1 heading above the first step.
func title(headings []*markdown.Block, steps []Section) string {
	if len(headings) == 0 || len(steps) > 0 && headings[0].Line > steps[0].Line {
		return ""
	}
	return collapse(render(headings[0].Inline))
}
