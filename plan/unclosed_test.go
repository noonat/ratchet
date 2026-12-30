package plan_test

import (
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"

	"github.com/noonat/ratchet/internal/markdown"
	"github.com/noonat/ratchet/plan"
)

// plans is how many damaged plans TestNothingIsLostSilently makes. For more of
// them than the suite has time for:
//
//	go test ./plan -run TestNothingIsLostSilently -v -args -plans=100000
var plans = flag.Int("plans", 150, "damaged plans to generate")

// closer is the closing line or end marker of a block in a written plan. left
// is what the line holds without it, and empty for a line that goes with it.
type closer struct {
	opening int
	line    int
	left    string
}

// writer writes a plan with blocks at several depths, and notes where each
// block ends.
type writer struct {
	*rand.Rand
	lines   []string
	closers []closer
	nested  int
	// defined are the lines, from 1, that look like a todo after a link
	// definition.
	defined []int
}

func (w *writer) add(prefix string, lines ...string) {
	for _, line := range lines {
		w.lines = append(w.lines, strings.TrimRight(prefix+line, " "))
	}
}

func (w *writer) block(prefix, opening, closing string, content ...string) {
	first := len(w.lines)
	w.add(prefix, opening)
	w.add(prefix, content...)
	w.closers = append(w.closers, closer{opening: first, line: len(w.lines)})
	w.add(prefix, closing, "")
}

// comment writes a comment that ends on the line it starts on.
func (w *writer) comment(prefix string) {
	w.closers = append(w.closers, closer{opening: len(w.lines), line: len(w.lines), left: strings.TrimRight(prefix+"<!-- x", " ")})
	w.add(prefix, "<!-- x -->", "")
}

// code writes code or a comment, which holds nothing that Ratchet reads.
func (w *writer) code(prefix string) {
	content := [][]string{{"x"}, {"x", "", "y"}, {}, {"- [ ] not a todo"}}[w.IntN(4)]
	switch w.IntN(11) {
	case 0:
		w.block(prefix, "```sh", "```", content...)
	case 1:
		w.block(prefix, "~~~sh", "~~~", content...)
	case 2:
		w.block(prefix, "```", "```", content...)
	case 3:
		w.block(prefix, "````md", "````", "```go", "y", "```")
	case 4:
		w.block(prefix, "<!--", "-->", content...)
	case 5:
		w.block(prefix, "<script>", "</script>", "x")
	case 6:
		w.block(prefix, "<?php", "?>", "x")
	case 7:
		w.block(prefix, "<!DOCTYPE", ">", "x")
	case 8:
		w.block(prefix, "<![CDATA[", "]]>", content...)
	case 9:
		w.block(prefix, "<pre>", "</pre>", content...)
	case 10:
		w.comment(prefix)
	}
}

// container writes code at the top level, under a note or in a quote.
func (w *writer) container() {
	switch w.IntN(3) {
	case 0:
		w.code("")
	case 1:
		w.add("", "- note", "")
		w.code("  ")
	case 2:
		w.code("> ")
		w.add("", "")
	}
}

// afterDefinition writes a list item with a link definition before its
// checkbox, with or without a blank line between them.
func (w *writer) afterDefinition(prefix, name string) {
	w.add(prefix, "- [u]: x.md")
	if w.IntN(2) == 0 {
		w.add(prefix, "")
	}
	mark := []string{"[ ] ", "[x] ", "[/] ", "[-] ", "[] ", "[?] "}[w.IntN(6)]
	w.defined = append(w.defined, len(w.lines)+1)
	w.add(prefix+"  ", mark+name)
	w.add("", "")
}

func (w *writer) todo(prefix, name string, depth int) {
	w.add(prefix, []string{"- [ ] ", "- [x] ", "- [/] ", "- [-] "}[w.IntN(4)]+name, "")
	for i := range w.IntN(3) {
		if depth < 3 && w.IntN(2) == 0 {
			w.nested++
			w.todo(prefix+"  ", fmt.Sprintf("%s.%d", name, i), depth+1)
		} else {
			w.code(prefix + "  ")
		}
		if w.IntN(8) == 0 {
			w.afterDefinition(prefix+"  ", name+" defined")
		}
	}
}

// gates writes a step block at the top level, under a note, in a quote or in a
// note in a quote.
func (w *writer) gates(step int) {
	fence := []string{"```", "~~~", "````"}[w.IntN(3)]
	prefix := []string{"", "  ", "> ", ">   "}[w.IntN(4)]
	switch prefix {
	case "  ":
		w.add("", "- note", "")
	case ">   ":
		w.add("> ", "- note", "")
	}
	w.block(prefix, fence+"ratchet", fence, fmt.Sprintf("gates: [make %d]", step))
	if strings.HasPrefix(prefix, ">") {
		w.add("", "")
	}
}

func (w *writer) plan() {
	w.add("", "---", "ratchet: 1", "plan: p-1234abcd", "repos: [api]", "---", "")
	for step := range 2 + w.IntN(3) {
		w.add("", fmt.Sprintf("## Step %d", step), "")
		if w.IntN(2) == 0 {
			w.gates(step)
		}
		for i := range 1 + w.IntN(3) {
			w.todo("", fmt.Sprintf("todo %d.%d", step, i), 0)
			if w.IntN(3) == 0 {
				w.container()
			}
			if w.IntN(6) == 0 {
				w.afterDefinition("", fmt.Sprintf("defined %d.%d", step, i))
			}
		}
	}
	if w.IntN(2) == 0 {
		w.add("", "## Record", "")
		var rows []string
		for i := range 1 + w.IntN(3) {
			rows = append(rows, fmt.Sprintf(`{"at":"2026-12-21T09:14:4%dZ","event":"park","by":"user","reason":"x"}`, i))
		}
		w.block("", "```ratchet-record", "```", rows...)
	}
}

// contents names each todo, gate, row and unknown mark of a plan.
func contents(p *plan.Plan) []string {
	var found []string
	for _, step := range p.Steps() {
		for _, todo := range step.Todos {
			found = append(found, fmt.Sprintf("%s: todo %d %s", step.Title, todo.State, todo.Text))
		}
		block, _ := p.Block(step)
		for _, gate := range block.Gates {
			found = append(found, fmt.Sprintf("%s: gate %s", step.Title, gate.Run))
		}
	}
	marks := 0
	for _, f := range p.Findings {
		if f.Code == api.FindingCodeUnknownMark {
			marks++
			found = append(found, fmt.Sprintf("unknown mark %d", marks))
		}
	}
	for _, row := range p.Rows {
		found = append(found, fmt.Sprintf("row %s %s", row.Event, row.At))
	}
	return found
}

func refused(p *plan.Plan) bool {
	return p.Errors != nil || p.AboveSteps != nil ||
		slices.ContainsFunc(p.Steps(), func(s plan.Section) bool { return s.Errors != nil })
}

// closedLater returns the kind of the block that opens at the line, from 1, when
// it has an end again, which a later line has to give it.
func closedLater(blocks []*markdown.Block, line int) (markdown.Kind, bool) {
	for _, b := range blocks {
		if b.Line == line && b.Closed && (b.Kind == markdown.KindFencedCode || b.Kind == markdown.KindHTML) {
			return b.Kind, true
		}
		if kind, ok := closedLater(b.Children, line); ok {
			return kind, true
		}
	}
	return 0, false
}

// A plan that loses the closing line or the end marker of one block, or of two,
// is refused or keeps every todo, gate and row. The exception is a block that a
// later line closes, where CommonMark says that what is between is its content:
// ~~~ratchet inside a fence of backticks, a step block or a todo after a <!--
// that a later --> ends, and a fence that a later bare fence closes.
//
// Not parallel: -plans can make it take minutes.
func TestNothingIsLostSilently(t *testing.T) {
	g := rand.New(rand.NewPCG(5, 6))
	counts := map[string]int{}
	nested := 0
	for made := 0; made < *plans; {
		w := &writer{Rand: g}
		w.plan()
		if len(w.closers) < 2 {
			continue
		}
		made++
		nested += w.nested
		whole := plan.Parse([]byte(strings.Join(w.lines, "\n") + "\n"))
		if refused(whole) {
			t.Fatalf("errors %q, %+v in\n%s", errorsOf(whole), whole.Steps(), strings.Join(w.lines, "\n"))
		}
		for _, line := range w.defined {
			warned := slices.ContainsFunc(whole.Findings, func(f plan.Finding) bool {
				return f.Code == api.FindingCodeUnknownMark && f.Line == line
			})
			if !warned {
				t.Fatalf("no unknown-mark at line %d of\n%s", line, strings.Join(w.lines, "\n"))
			}
		}

		removed := 1 + g.IntN(2)
		picked := g.Perm(len(w.closers))[:removed]
		var gone []int
		left := map[int]string{}
		for _, i := range picked {
			if c := w.closers[i]; c.left == "" {
				gone = append(gone, c.line)
			} else {
				left[c.line] = c.left
			}
		}
		var lines []string
		for i, line := range w.lines {
			if s, ok := left[i]; ok {
				line = s
			}
			if !slices.Contains(gone, i) {
				lines = append(lines, line)
			}
		}
		content := []byte(strings.Join(lines, "\n") + "\n")
		damaged := plan.Parse(content)
		kept := contents(damaged)
		lost := slices.ContainsFunc(contents(whole), func(item string) bool { return !slices.Contains(kept, item) })
		result := "kept everything"
		switch {
		case refused(damaged):
			result = "refused"
		case lost:
			result = ""
			doc := markdown.Parse(content)
			for _, i := range picked {
				at := w.closers[i].opening
				for _, line := range gone {
					if line < w.closers[i].opening {
						at--
					}
				}
				if kind, ok := closedLater(doc.Blocks, at+1); ok {
					result = "lost, a later line closes a fence"
					if kind == markdown.KindHTML {
						result = "lost, a later line closes an HTML block"
					}
				}
			}
			if result == "" {
				t.Fatalf("lost silently: %q became %q\n%s", contents(whole), kept, content)
			}
		}
		counts[fmt.Sprintf("%d removed, %s", removed, result)]++
	}
	t.Logf("%d plans with %d nested todos", *plans, nested)
	for _, result := range slices.Sorted(maps.Keys(counts)) {
		t.Logf("%6d  %s", counts[result], result)
	}
}
