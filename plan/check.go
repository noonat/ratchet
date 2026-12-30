package plan

import (
	"bytes"
	"math"
	"reflect"
	"slices"

	"github.com/noonat/ratchet/internal/markdown"
)

// check parses the result of an edit and compares it with the plan that was
// edited. An edit changes lines that it found through one parse, and a line can
// mean more than what it was found for: a flow mapping in front matter has every
// key on one line. A parse takes milliseconds, so every result is read.
func (p *Plan) check(content []byte, made result) error {
	after := parseAs(made.content, max(made.version, p.supported))
	// The plan that results is readable, or no worse than it was.
	allowed := len(p.Errors)
	if made.document {
		allowed = 0
	}
	switch {
	case len(after.Errors) > allowed || !after.IsPlan:
		return editByHandError("the plan could not be read afterwards")
	}

	switch {
	case made.id != "" && after.ID != made.id,
		made.version != 0 && after.Version != made.version,
		made.priority != nil && after.Priority != *made.priority:
		return editByHandError("the front matter would not hold the new value")
	}
	if !reflect.DeepEqual(p.front(made.keys), after.front(made.keys)) {
		return editByHandError("another part of the front matter would change")
	}
	if !reflect.DeepEqual(p.body(!made.document), after.body(!made.document)) {
		return editByHandError("other text would change")
	}
	rows := slices.Concat(comparableRows(p.Rows), comparableRows(made.rows))
	if !reflect.DeepEqual(rows, comparableRows(after.Rows)) {
		return editByHandError("the record would not hold the rows as they are meant to be")
	}
	// The steps of a file that was no plan were not read, and follow from the
	// text.
	if !made.document && !reflect.DeepEqual(p.items(made.states), after.items(nil)) {
		return editByHandError("a step or a todo would change")
	}
	// A comment, a blank line or an ending can change and every parse read as
	// it did.
	if !sameOutside(content, made.content, made.replaced) {
		return editByHandError("bytes outside the change would differ")
	}
	return nil
}

// sameOutside reports whether after is before with only the replaced ranges
// changed.
func sameOutside(before, after []byte, replaced []span) bool {
	from, to := 0, 0
	for _, r := range replaced {
		kept := r.start - from
		if kept < 0 || r.end < r.start || r.end > len(before) || to+kept+len(r.text) > len(after) ||
			!bytes.Equal(before[from:r.start], after[to:to+kept]) {
			return false
		}
		from, to = r.end, to+kept+len(r.text)
	}
	return bytes.Equal(before[from:], after[to:])
}

func comparableRows(rows []Row) []Row {
	var found []Row
	for _, row := range rows {
		found = append(found, row.comparable())
	}
	return found
}

// front returns the values of the front matter but for the keys that the edit
// changes.
func (p *Plan) front(changed []string) map[string]any {
	if p.doc.FrontMatter == nil {
		return nil
	}
	value, err := tree(p.doc.FrontMatter.Content, 2, frontMatter)
	if err != nil {
		return nil
	}
	found, _ := value.(map[string]any)
	for _, key := range changed {
		delete(found, key)
	}
	if len(found) == 0 {
		return nil
	}
	return found
}

// item is a section or a todo, without its place in the file.
type item struct {
	Kind  SectionKind
	State State
	ID    string
	Title string
}

// items returns the sections above the record and their todos, with the states
// given by ID in place of the ones they have.
func (p *Plan) items(states map[string]State) []item {
	// The first row can add the record's heading, which opens a section.
	end := math.MaxInt
	for i, b := range p.doc.Blocks {
		if p.recordStartsAt(i) {
			end = b.Line
			break
		}
	}
	var found []item
	for _, s := range p.Sections {
		if s.Line >= end {
			break
		}
		found = append(found, item{Kind: s.Kind, ID: s.ID, Title: s.Title})
		for _, todo := range s.Todos {
			state := todo.State
			if to, ok := states[todo.ID]; ok {
				state = to
			}
			found = append(found, item{State: state, ID: todo.ID, Title: todo.Text})
		}
	}
	return found
}

// shape is a block as it is read, without its offsets.
type shape struct {
	// Kind identifies the Markdown construct being compared.
	Kind markdown.Kind
	// Depth counts the enclosing list items and block quotes.
	Depth int
	// Level is the heading level, when the block is a heading.
	Level int
	// First is the starting number of an ordered list.
	First int
	// Ordered reports whether the block is an ordered list.
	Ordered bool
	// Closed records whether a code fence or HTML block has ended.
	Closed bool
	// Align holds the column alignments of a table.
	Align []markdown.Align
	// Info is the info string after the opening code fence.
	Info string
	// Source holds the literal text of code, HTML, and link definitions.
	Source string
	// Excess holds the cells beyond the header's columns in a table row.
	Excess []string
	// Text holds the inline nodes with offsets removed and, for a marked edit,
	// with the todo checkbox removed.
	Text []markdown.Inline
	// Children holds the nested blocks in document order.
	Children []shape
}

// body returns the blocks above the record. With marked, a todo's text is
// without its checkbox, so that a change of mark is no change of text.
func (p *Plan) body(marked bool) []shape {
	todos := map[int]struct{}{}
	if marked {
		for _, s := range p.Steps() {
			for _, todo := range s.Todos {
				todos[todo.Line] = struct{}{}
			}
		}
	}
	text := map[*markdown.Block][]markdown.Inline{}
	var read func(b *markdown.Block) shape
	read = func(b *markdown.Block) shape {
		if box, ok := itemCheckbox(b); ok && !box.defined && box.inside == "" {
			if _, todo := todos[box.block.Line]; todo {
				text[box.block] = afterCheckbox(box)
			}
		}
		found := shape{
			Kind: b.Kind, Depth: b.Depth, Level: b.Level, First: b.First, Ordered: b.Ordered, Closed: b.Closed,
			Align: b.Align, Info: b.Info, Excess: b.Excess,
		}
		switch b.Kind {
		case markdown.KindFencedCode, markdown.KindIndentedCode, markdown.KindHTML, markdown.KindLinkDefinition:
			found.Source = b.Content()
		}
		nodes, todo := text[b]
		if !todo {
			nodes = b.Inline
		}
		found.Text = unplaced(nodes)
		for _, child := range b.Children {
			found.Children = append(found.Children, read(child))
		}
		return found
	}
	var found []shape
	for i, b := range p.doc.Blocks {
		if p.recordStartsAt(i) {
			break
		}
		found = append(found, read(b))
	}
	return found
}

// unplaced returns the nodes without their offsets.
func unplaced(nodes []markdown.Inline) []markdown.Inline {
	var found []markdown.Inline
	for _, n := range nodes {
		n.Start = 0
		n.Children = unplaced(n.Children)
		found = append(found, n)
	}
	return found
}
