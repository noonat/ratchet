package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/markdown"
)

const (
	recordInfo       = "ratchet-record"
	conflictInRecord = "a merge conflict marker in the record: keep both sides' rows, the current side's first, " +
		"delete the marker lines and, in a diff3 conflict, the lines from ||||||| to =======, and nothing else, then run ratchet check"
)

// recordFences returns the fenced blocks in b, or b itself, that are or were
// meant to be the record. Under the record's heading, so is any misspelling of
// a ratchet fence: ratchet-reco is two edits from ratchet-record, and reading it
// as a step block would leave the rows unread and the plan readable. Directly
// under that heading, so is a fenced block of any name, unless the section is a
// step, which can be titled Record and have code and a block of its own.
func recordFences(b *markdown.Block, underHeading, inStep bool) []*markdown.Block {
	found := fences(b, func(info string) bool {
		stepBlock, record := fenceName(info)
		return record || underHeading && stepBlock && (info != blockInfo || !inStep)
	})
	if underHeading && !inStep && b.Kind == markdown.KindFencedCode && !slices.Contains(found, b) {
		found = append(found, b)
	}
	return found
}

// unfencedRows reports a block that holds rows, or could, without the record's
// fence: indented code, and a paragraph with a line that starts with {.
func unfencedRows(b *markdown.Block) bool {
	return b.Kind == markdown.KindIndentedCode || b.Kind == markdown.KindParagraph &&
		slices.ContainsFunc(b.Lines, func(line markdown.TextLine) bool { return strings.HasPrefix(line.Text, "{") })
}

// readRecord reads the rows of the record, which is the last thing in the file,
// under a level-2 Record heading (FMT-11).
func (p *Plan) readRecord(doc *markdown.Document, content []byte) {
	for i, b := range doc.Blocks {
		underHeading := i > 0 && isRecordHeading(doc.Blocks[i-1])
		inStep := underHeading && slices.ContainsFunc(p.Steps(), func(s Section) bool {
			return s.Line == doc.Blocks[i-1].Line
		})
		if underHeading && !inStep && unfencedRows(b) {
			p.unreadable(b.Line, "the record's rows go in a block fenced "+recordInfo)
		}
		for _, fence := range recordFences(b, underHeading, inStep) {
			switch {
			case fence != b || !underHeading:
				p.unreadable(fence.Line, "a record block is under a level-2 Record heading, outside any list or quote")
			case fence.Info != recordInfo:
				p.unreadable(fence.Line, fmt.Sprintf("the record's fence says %s and nothing else, not %q", recordInfo, fence.Info))
			// hiddenFences has the error, and where the rows end is not known.
			case !fence.Closed:
			default:
				p.record = fence
				p.readRows(fence)
				rest := string(content[fence.End:])
				if after := strings.TrimSpace(rest); after != "" {
					offset := fence.End + strings.Index(rest, after)
					p.unreadable(doc.Line(offset), "there is text after the record, which has to be last in the file")
				}
			}
		}
	}
}

func isRecordHeading(b *markdown.Block) bool {
	return b.Kind == markdown.KindHeading && b.Level == 2 && collapse(render(b.Inline)) == "Record"
}

func (p *Plan) readRows(record *markdown.Block) {
	// Prettier writes a blank line into an empty fence, so a record of blank
	// lines has no row. A blank line beside a row is still an error.
	if !slices.ContainsFunc(record.Lines, func(line markdown.TextLine) bool { return strings.TrimSpace(line.Text) != "" }) {
		return
	}
	marked := false
	for i, line := range record.Lines {
		// The content starts on the line after the fence.
		at := record.Line + 1 + i
		if isConflictMarker(line.Text) {
			if !marked {
				p.unreadable(at, conflictInRecord)
			}
			marked = true
			continue
		}
		row, err := ParseRow(line.Text)
		if err != nil {
			p.Errors = append(p.Errors, Problem{Line: at, Message: "the record row: " + err.Error(), Code: api.FindingCodeBadRow})
			continue
		}
		row.Line = at
		p.Rows = append(p.Rows, row)
	}
}

// isConflictMarker reports a line that git adds around the two sides of a
// conflict.
func isConflictMarker(line string) bool {
	first, _, _ := strings.Cut(line, " ")
	return slices.Contains([]string{"<<<<<<<", "|||||||", "=======", ">>>>>>>"}, first)
}

// findConflict makes a plan with a conflict marker outside its code unreadable.
// The two sides of a conflict can hold different steps and todos, and a line of
// >>>>>>> starts a quote, whose todos are not the plan's, so no part of the
// plan is known to be whole (FMT-10). A marker inside a code block is content,
// but for a step block, where it is that step's error, and the record.
func (p *Plan) findConflict(doc *markdown.Document, content []byte) {
	// Only a fence of the top level can hold a line that starts in the first
	// column. Such a line ends a list, a quote and indented code.
	inCode := map[int]struct{}{}
	for _, b := range doc.Blocks {
		if b.Kind == markdown.KindFencedCode {
			for line := b.Line; line <= doc.Line(b.End); line++ {
				inCode[line] = struct{}{}
			}
		}
	}

	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(content)), "\n")
	for i, line := range lines {
		// A line of ======= alone underlines a title, and one of ||||||| is
		// only between the other two.
		marker := strings.HasPrefix(line, "<<<<<<< ") || strings.HasPrefix(line, ">>>>>>> ")
		if _, fenced := inCode[i+1]; marker && !fenced {
			p.unreadable(i+1, "a merge conflict marker: resolve the conflict before the plan is worked")
			return
		}
	}
}
