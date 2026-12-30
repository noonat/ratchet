package plan

import (
	"slices"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/markdown"
)

// Hashed is the part of a plan that the ready hashes read (STA-9).
type Hashed struct {
	// Front holds the parsed values of the front matter, without the keys that
	// neither hash reads.
	Front map[string]any
	// Above lists the step blocks above the first step in file order.
	Above []StepBlock
	// Steps lists the blocks of each step in file order.
	Steps [][]StepBlock
	// Body holds the top-level blocks of the text: those after the front
	// matter and above the record's heading, without the Decisions section.
	Body []*markdown.Block
	// StepBlocks holds every step block of Body, by its fence.
	StepBlocks map[*markdown.Block]StepBlock
	// Todos holds, for each todo's list item in Body, the text of its first
	// paragraph without the checkbox.
	Todos map[*markdown.Block][]markdown.Inline
}

// StepBlock is a fenced block that is, or was meant to be, a step block.
type StepBlock struct {
	// Fence identifies the Markdown block that contains the declaration.
	Fence *markdown.Block
	// Value is the parsed YAML, nil for an empty block and for an unreadable
	// one.
	Value any
	// Unreadable reports a block with an error (FMT-10). Its lines are all that
	// is known of it.
	Unreadable bool
}

// Lines returns the block's exact lines.
func (b StepBlock) Lines() string { return CodeLines(b.Fence) }

// CodeLines returns a code block's lines without the indentation and markers
// of what is around it, each ended by a line feed. A block whose one line is
// empty has none, because prettier writes that line into an empty fence.
func CodeLines(b *markdown.Block) string {
	if len(b.Lines) == 1 && b.Lines[0].Text == "" {
		return ""
	}
	return b.Content()
}

// unhashedKeys are the front matter's keys that neither hash reads.
var unhashedKeys = []string{"ratchet", "plan", "priority", "group"}

// Hashed returns what the ready hashes read. A plan with an error has no
// hashes.
func (p *Plan) Hashed() (*Hashed, error) {
	if !p.IsPlan || len(p.Errors) > 0 {
		return nil, errors.New("a file with no plan that can be read has nothing to hash")
	}
	front, err := tree(p.doc.FrontMatter.Content, 2, frontMatter)
	if err != nil {
		return nil, err
	}
	h := &Hashed{
		StepBlocks: map[*markdown.Block]StepBlock{},
		Todos:      map[*markdown.Block][]markdown.Inline{},
	}
	// Front matter that makes a plan without an error is a mapping.
	h.Front, _ = front.(map[string]any)
	for _, key := range unhashedKeys {
		delete(h.Front, key)
	}

	first := slices.IndexFunc(p.Sections, func(s Section) bool { return s.Kind == SectionKindStep })
	steps := map[int]int{}
	todos := map[int]struct{}{}
	for i, s := range p.Sections {
		if s.Kind != SectionKindStep {
			continue
		}
		steps[i] = len(h.Steps)
		h.Steps = append(h.Steps, nil)
		for _, todo := range s.Todos {
			todos[todo.Line] = struct{}{}
		}
	}

	section := -1
	for i, b := range p.doc.Blocks {
		if p.recordStartsAt(i) {
			break
		}
		if b.Kind == markdown.KindHeading && b.Level == 2 {
			section++
		}
		if section >= 0 && p.Sections[section].Kind == SectionKindDecisions {
			continue
		}
		h.Body = append(h.Body, b)
		h.findTodos(b, todos)
		for _, fence := range stepFences(b) {
			above := first < 0 || section < first
			var errs []Problem
			step, isStep := steps[section]
			if isStep {
				errs = p.Sections[section].Errors
			}
			found, err := p.stepBlock(fence, above || len(errs) > 0, isStep)
			if err != nil {
				return nil, err
			}
			h.StepBlocks[fence] = found
			switch {
			case above:
				h.Above = append(h.Above, found)
			case isStep:
				h.Steps[step] = append(h.Steps[step], found)
			}
		}
	}
	return h, nil
}

// recordStartsAt reports the top-level block at index i being the record's
// heading: the one over the record, or a Record heading that ends the file,
// which the first record write puts the record under.
func (p *Plan) recordStartsAt(i int) bool {
	blocks := p.doc.Blocks
	if !isRecordHeading(blocks[i]) {
		return false
	}
	return i == len(blocks)-1 || blocks[i+1].Kind == markdown.KindFencedCode && blocks[i+1].Info == recordInfo
}

// stepBlock reads a step block. unreadable says that an error is known already,
// and checked that the block is a step's, which was read when the plan was.
func (p *Plan) stepBlock(fence *markdown.Block, unreadable, checked bool) (StepBlock, error) {
	// The blocks of a section that is no step are not read with the plan.
	if !unreadable && !checked {
		_, problems := p.parseBlock(fence)
		// An unclosed one there makes the plan unreadable, so it is not met.
		unreadable = len(problems) > 0
	}
	if unreadable {
		return StepBlock{Fence: fence, Unreadable: true}, nil
	}
	value, err := tree(fence.Content(), fence.Line+1, blockName)
	return StepBlock{Fence: fence, Value: value}, err
}

// tree parses YAML that the plan was read from without an error.
func tree(content string, firstLine int, what string) (any, error) {
	root, problem := markdown.ParseYAML(content, firstLine, what)
	if problem != nil {
		return nil, errors.New(problem.Message)
	}
	value, problem := root.Tree()
	if problem != nil {
		return nil, errors.New(problem.Message)
	}
	return value, nil
}

// findTodos adds the items in b that are todos, which are those whose checkbox
// is on the line of one.
func (h *Hashed) findTodos(b *markdown.Block, lines map[int]struct{}) {
	if box, ok := itemCheckbox(b); ok && !box.defined && box.inside == "" {
		if _, todo := lines[box.block.Line]; todo {
			h.Todos[b] = afterCheckbox(box)
		}
	}
	for _, child := range b.Children {
		h.findTodos(child, lines)
	}
}

// Render returns the text of the nodes as it is shown, with no markup.
func Render(nodes []markdown.Inline) string {
	return render(nodes)
}
