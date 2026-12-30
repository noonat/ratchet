package plan_test

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
	"github.com/noonat/ratchet/plan"
)

// FuzzParse checks that Parse returns, and that what it returns names lines of
// the file, has one ID for each item of a plan it can read and holds rows that
// can be written again. To fuzz it for 30 seconds:
//
//	go test ./plan -run '^$' -fuzz FuzzParse -fuzztime 30s
//
// Not parallel: testing.F has no Parallel.
func FuzzParse(f *testing.F) {
	matterPrefix := matter(
		"ratchet: 1",
		"plan: p-1234abcd",
		"repos: [api, web]",
		"gates: [{run: a, repo: api, timeout: 1m}]",
		"priority: P1",
		"depends_on: [p-3e9a0c51]",
		"group: g",
	)
	for _, seed := range []string{
		"",
		"---",
		"---\n",
		"---\nratchet: 1\n\n## S\n",
		"---\nratchet:1\n---\n",
		"---\n--- # c\n  a: 1\nratchet: 1\n---\n",
		matterPrefix + "# T\n\n## S\n\n```ratchet\ngates: [{run: b, repo: web, dir: d}]\nacks: [{name: n, claim: c}]\n" +
			"files: [api/a]\nreads: [web/b]\nafter_landing: true\n```\n\n- [ ] a\n  - [x] b\n-\t[/] c\n\n## Decisions\n\n- [-] d\n",
		record(park, `{"at":"2026-12-21T09:14:40Z","event":"close","by":"ratchet","step":"s","title":"t",`+
			`"relied":[{"run":"r","repo":"a","dir":".","step":"s","at":"2026-12-21T09:14:40Z","reused":true}],"trees":{"a":null},"acks":["x"]}`),
		record("<<<<<<< HEAD", park, "=======", ">>>>>>> x"),
		frontPrefix + "```ratchet\n```\n\n## S\n\n<<<<<<< HEAD\n- [ ] a\n- [ ] a\n",
		// What fuzzing the Markdown reader found, in a plan.
		frontPrefix + "## S\n\n- ```\n\ta\n\n<!--\n-->\n[x]: /u\nb\n===\n*\n-\n1. \t\n",
		frontPrefix + "## S\n\n* ```\n\t0\n <A00>\n0",
		frontPrefix + "## S\n\n>\t#\n\n   *\t\t0\n     0",
		frontPrefix + "## S\n\n- a\n  \t- b\n> \t>\n- -\t  ```\n\t\tx\n- \n  1. a\n- [ ] a\n--\n- #\n",
		"\ufeff```\n\n\n",
		// Step blocks that a list or a quote cuts off.
		frontPrefix + "## S\n\n> ```ratchet\n> gates:\n>   - make build\n  - make test\n> ```\n\n- [ ] a\n",
		frontPrefix + "## S\n\n- note:\n\n  ```ratchet\n  gates:\n    - make build\n- make test\n\n- [ ] a\n",
		frontPrefix + "## S\n\n- ```ratchet\ngates: [make]\n\n- [ ] a\n",
		// Step blocks and the record inside a block that was not closed.
		frontPrefix + "## A\n\n```sh\nx\n\n```ratchet\ngates: [make]\n```\n\n- [ ] a\n",
		frontPrefix + "- [ ] a\n\n```sh\nx\n\n## Record\n\n```ratchet-record\n" + park + "\n```\n",
		frontPrefix + "## A\n\n- [ ] a\n\n```sh\nx\n\n## B\n\n```ratchet\n```\n\n- [ ] b\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, content []byte) {
		p := plan.Parse(content)
		lines := bytes.Count(content, []byte("\n")) + bytes.Count(content, []byte("\r")) + 1
		inFile := func(what string, line int) {
			if line < 1 || line > lines {
				t.Fatalf("%s is at line %d of %d", what, line, lines)
			}
		}
		for _, e := range p.Errors {
			inFile(e.Message, e.Line)
		}
		for _, finding := range p.Findings {
			inFile(finding.Message, finding.Line)
		}
		for _, e := range p.AboveSteps {
			inFile(e.Message, e.Line)
		}
		seen := map[string]struct{}{}
		for _, step := range p.Steps() {
			block, unknown := p.Block(step)
			for _, e := range unknown {
				inFile(e.Message, e.Line)
			}
			if block.Line != 0 {
				inFile("a block", block.Line)
			}
			for _, todo := range step.Todos {
				inFile("a todo", todo.Line)
				if todo.Mark <= 0 || todo.Mark >= len(content) || content[todo.Mark-1] != '[' {
					t.Fatalf("the mark of %+v is not after a [", todo)
				}
				if _, duplicate := seen[todo.ID]; p.Errors == nil && (todo.ID == "" || duplicate) {
					t.Fatalf("the todo %+v has no ID of its own", todo)
				}
				seen[todo.ID] = struct{}{}
			}
		}
		if p.IsPlan && p.Errors == nil && p.Version <= 1 {
			fencesAreRead(t, content)
		}
		for _, row := range p.Rows {
			inFile("a row", row.Line)
			if line, err := row.Encode(); err != nil {
				t.Fatalf("row %+v: %v", row, err)
			} else if again, err := plan.ParseRow(line); err != nil {
				t.Fatalf("%s: %v", line, err)
			} else if second, err := again.Encode(); err != nil || second != line {
				t.Fatalf("%s is written again as %s (%v)", line, second, err)
			}
		}
	})
}

// exactFence is a line that opens a fence of exactly ratchet or
// ratchet-record. It is written apart from the parser's reading of such lines,
// which it checks.
var exactFence = regexp.MustCompile(
	"^(?:[ \t]|>|[-+*][ \t]|[0-9]{1,9}[.)][ \t])*(`{3,}|~{3,})[ \t]*ratchet(?:-record)?[ \t]*$",
)

// fencesAreRead checks that each such line of a plan that can be read opens a
// block, or is in one that a plan can show an example in.
func fencesAreRead(t *testing.T, content []byte) {
	t.Helper()
	doc := markdown.Parse(content)
	text := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(string(content), "\ufeff"), "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	first := 1
	if doc.FrontMatter != nil {
		first = doc.Line(doc.FrontMatter.End) + 1
	}
	var blocks []*markdown.Block
	var walk func(found []*markdown.Block)
	walk = func(found []*markdown.Block) {
		for _, b := range found {
			blocks = append(blocks, b)
			walk(b.Children)
		}
	}
	walk(doc.Blocks)
	for n := first; n <= len(lines); n++ {
		match := exactFence.FindStringSubmatch(lines[n-1])
		if match == nil {
			continue
		}
		read := slices.ContainsFunc(blocks, func(b *markdown.Block) bool {
			within := b.Line <= n && n <= doc.Line(b.End)
			switch b.Kind {
			case markdown.KindFencedCode:
				if b.Line == n {
					return true
				}
				outer := strings.TrimLeft(lines[b.Line-1], " \t>-+*.)0123456789")
				run := len(outer) - len(strings.TrimLeft(outer, outer[:1]))
				return within && b.Closed && (outer[0] != match[1][0] || run > len(match[1]))
			case markdown.KindIndentedCode, markdown.KindHTML:
				return within
			}
			return false
		})
		if !read {
			t.Fatalf("line %d opens a fence that nothing reads: %q", n, lines[n-1])
		}
	}
}
