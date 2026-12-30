package plan

import (
	"cmp"
	"regexp"
	"slices"

	"github.com/noonat/ratchet/internal/markdown"
)

const (
	unreadGates = "this looks like the step's gates and was not read; write them above the step's first todo, " +
		"between a line of ```ratchet and a line of ```, neither indented nor inside HTML"
	unreadAbove = "this looks like gates and was not read, above the first step, so no step's gate is known; " +
		"write a gate of every step in the front matter, one of a single step in its ```ratchet block, " +
		"and an example in Decisions"
)

// gatesKey is the start of a line that gives a gates key.
var gatesKey = regexp.MustCompile(`(?i)^["']?gates["']?[ \t]*:`)

// unreadGates makes a step's gate unknown where its section holds what looks
// like gates and is not read as them, so that a close does not run less than
// the author wrote (FMT-10). It reports a line of indented code or HTML that
// opens a ratchet fence, and in a section with no step block, a line that
// starts a gates key. Above the first step, the same lines make every step's
// gate unknown, as a step block there does.
func (p *Plan) unreadGates(doc *markdown.Document) {
	var hidden []*markdown.Block
	blocks := map[int]struct{}{}
	var walk func(found []*markdown.Block)
	walk = func(found []*markdown.Block) {
		for _, b := range found {
			stepBlock, _ := fenceName(b.Info)
			switch {
			case b.Kind == markdown.KindIndentedCode || b.Kind == markdown.KindHTML:
				hidden = append(hidden, b)
			case b.Kind == markdown.KindFencedCode && stepBlock:
				blocks[b.Line] = struct{}{}
			}
			walk(b.Children)
		}
	}
	walk(doc.Blocks)

	for first := 0; first < len(p.Sections); {
		// A line of dashes under a gates key makes it a heading, which starts
		// no section of its author's, so it is read with the one above.
		next := first + 1
		for next < len(p.Sections) && underlinedGates(doc, p.Sections[next].Line) {
			next++
		}
		p.unreadIn(doc, p.Sections[first:next], p.sectionEnd(next), hidden, blocks)
		first = next
	}
	p.unreadAboveSteps(doc, hidden, blocks)
}

// unreadAboveSteps reports the lines above the first step, outside Decisions.
func (p *Plan) unreadAboveSteps(doc *markdown.Document, hidden []*markdown.Block, blocks map[int]struct{}) {
	first := slices.IndexFunc(p.Sections, func(s Section) bool { return s.Kind == SectionKindStep })
	end := p.sectionEnd(len(p.Sections))
	if first >= 0 {
		end = p.Sections[first].Line
	}
	above := func(line int) bool {
		kind := SectionKindProse
		for _, s := range p.Sections {
			if s.Line <= line {
				kind = s.Kind
			}
		}
		return line < end && kind != SectionKindDecisions
	}
	for _, line := range unreadLines(doc, above, hidden, blocks) {
		p.AboveSteps = append(p.AboveSteps, Problem{Line: line, Message: unreadAbove})
	}
	slices.SortStableFunc(p.AboveSteps, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
}

// unreadLines returns the lines, of those that are inside, that look like gates
// and are not read. A gates key is one only with no step block inside.
func unreadLines(
	doc *markdown.Document,
	inside func(line int) bool,
	hidden []*markdown.Block,
	blocks map[int]struct{},
) []int {
	declared := false
	for line := range blocks {
		declared = declared || inside(line)
	}
	var found []int
	for _, line := range doc.Lines {
		if !inside(line.Line) {
			continue
		}
		fence, opens := markdown.ContentFence(line.Text)
		stepBlock, _ := fenceName(fence.Info)
		unread := opens && stepBlock && slices.ContainsFunc(hidden, func(b *markdown.Block) bool {
			return b.Line <= line.Line && line.Line <= doc.Line(b.End)
		})
		if unread || !declared && gatesKey.MatchString(line.Text) {
			found = append(found, line.Line)
		}
	}
	return found
}

// sectionEnd is the line of the section of the index, and after the last line
// with none.
func (p *Plan) sectionEnd(i int) int {
	if i < len(p.Sections) {
		return p.Sections[i].Line
	}
	return int(^uint(0) >> 1)
}

// unreadIn reports the lines of one section as its author wrote it, which ends
// before the line end.
func (p *Plan) unreadIn(
	doc *markdown.Document,
	sections []Section,
	end int,
	hidden []*markdown.Block,
	blocks map[int]struct{},
) {
	// Decisions holds no step, so it has one here only when a gates line that
	// was underlined starts a step below it.
	if !slices.ContainsFunc(sections, func(s Section) bool { return s.Kind == SectionKindStep }) {
		return
	}
	inside := func(line int) bool { return line >= sections[0].Line && line < end }
	var found []Problem
	for _, line := range unreadLines(doc, inside, hidden, blocks) {
		found = append(found, Problem{Line: line, Message: unreadGates})
	}
	for i := range sections {
		if sections[i].Kind != SectionKindStep {
			continue
		}
		sections[i].Errors = append(sections[i].Errors, found...)
		slices.SortStableFunc(sections[i].Errors, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	}
}

// underlinedGates reports a heading at the line that is underlined, and not
// started with #, and has a line that starts a gates key. Only the lines of the
// heading are read. The underline itself can be a single dash, which is no line
// of doc.Lines.
func underlinedGates(doc *markdown.Document, heading int) bool {
	at := slices.IndexFunc(doc.Blocks, func(b *markdown.Block) bool {
		return b.Kind == markdown.KindHeading && b.Line == heading
	})
	if at < 0 {
		return false
	}
	last := doc.Line(doc.Blocks[at].End)
	return slices.ContainsFunc(doc.Lines, func(l markdown.BodyLine) bool {
		return l.Line >= heading && l.Line <= last && gatesKey.MatchString(l.Text)
	})
}
