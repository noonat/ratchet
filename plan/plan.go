// Package plan parses the content of a plan file into its front matter,
// sections and todos, with what is wrong and at which line. It reads no file
// (ENG-18).
package plan

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/markdown"
)

// Priority is how urgent a plan is, from P0, the most (ORD-14).
type Priority string

const (
	PriorityP0 Priority = "P0"
	PriorityP1 Priority = "P1"
	PriorityP2 Priority = "P2"
	PriorityP3 Priority = "P3"
)

// Plan is a parsed file. Front matter values with errors keep their zero values.
type Plan struct {
	// IsPlan is false for a document, which has nothing else set (FMT-1).
	IsPlan bool
	// Version is the declared plan format version.
	Version int
	// ID is the plan ID declared in front matter.
	ID string
	// Repos names the repositories the plan uses.
	Repos []string
	// Gates lists the gate commands declared in front matter.
	Gates []Gate
	// Priority is the plan's declared priority, when present.
	Priority Priority
	// DependsOn lists the plan's dependencies in declaration order.
	DependsOn []Dependency
	// Group is the plan's declared group, when present.
	Group string
	// GroupLine is the line of the group, and 0 with none.
	GroupLine int
	// Title is empty for a plan with no level-1 heading above its first step
	// (FMT-3).
	Title string
	// Sections are the level-2 sections, in order.
	Sections []Section
	// Rows are the record's, in the order of the file.
	Rows []Row
	// Errors make the whole plan unreadable: nothing in it can be started,
	// finished or closed (FMT-10).
	Errors []Problem
	// Findings are what ratchet check reports about a plan that can be read.
	Findings []Finding
	// AboveSteps are the step blocks above the first step, each of which makes
	// every step's gate unknown (FMT-10).
	AboveSteps []Problem

	// lineID is the ID on the plan line of front matter that gave none.
	lineID string
	// reposKnown is set when the front matter was read whole and its "repos" is
	// left out or read in full. Only then does the list say which repositories
	// the plan has.
	reposKnown bool
	// reposRead is set when a "repos" value was read without a problem.
	reposRead bool
	// doc is the file's Markdown, which the ready hashes read (hashed.go).
	doc *markdown.Document
	// record is the fenced block of the record, or nil with none that can be
	// read.
	record *markdown.Block
	// frontBroken is set when an error is one of the front matter's.
	frontBroken bool
	// supported is the newest format version that this parse reads.
	supported int
	// adopting is set for content that is read as a plan before it has the
	// keys of one.
	adopting bool
	// marked are the states that earlier edits of one Compose gave todos, by ID,
	// which a later edit reads in place of those in the content.
	marked map[string]State
}

// Problem is an error at a line of the file.
type Problem struct {
	// Line is the location of the error in the original file.
	Line int
	// Message describes the error.
	Message string
	// Code is set for an error whose code in AGC-22 does not follow from the
	// field of Plan that holds it.
	Code api.FindingCode
}

// Finding is one thing that ratchet check reports (AGC-22).
type Finding struct {
	// Code classifies the finding.
	Code api.FindingCode
	// Line locates the finding in the original file.
	Line int
	// Message describes the finding.
	Message string
}

// Dependency is an entry of depends_on.
type Dependency struct {
	// ID is the entry's text, which may not be a plan ID.
	ID string
	// Line is where the dependency entry appears in the original file.
	Line int
}

// Parse parses the content of a file. A plan with errors holds everything that
// could be read in spite of them.
func Parse(content []byte) *Plan {
	return parseAs(content, version)
}

// parseAs is Parse by a reader of the format versions up to supported. An edit
// that raises the version reads its result as the Ratchet that writes it would.
func parseAs(content []byte, supported int) *Plan {
	return (&Plan{supported: supported}).parse(content)
}

// asPlan reads content that lacks the keys of a plan as the plan it would be
// with them, so that what is wrong with it is said by its own lines.
func asPlan(content []byte, id string) *Plan {
	// The IDs of its items follow from its own.
	return (&Plan{supported: version, adopting: true, IsPlan: true, ID: id}).parse(content)
}

// parsed, when set by a test, is called for every parse.
var parsed func()

func (p *Plan) parse(content []byte) *Plan {
	if parsed != nil {
		parsed()
	}
	doc := markdown.Parse(content)
	p.doc = doc
	switch {
	case doc.FrontMatter != nil:
		p.readFrontMatter(doc.FrontMatter.Content)
	case doc.Unclosed:
		p.readUnclosed(doc.Opening)
	}
	p.frontBroken = len(p.Errors) > 0
	if p.IsPlan {
		p.readBody(doc.Blocks)
		p.requireRepos()
		p.findConflict(doc, content)
		p.checkUTF8(doc, content)
		// A newer format can write its items and its record in other ways.
		if !p.newer() {
			p.hiddenFences(doc)
			p.unreadGates(doc)
			p.identify()
			p.readRecord(doc, content)
		}
		slices.SortStableFunc(p.Errors, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	}
	return p
}

// checkUTF8 reports the first line that is not UTF-8. A row of the record
// cannot hold such text and the plan has no hash, so it could never be worked
// (FMT-10).
func (p *Plan) checkUTF8(doc *markdown.Document, content []byte) {
	for i := 0; i < len(content); {
		r, size := utf8.DecodeRune(content[i:])
		if r == utf8.RuneError && size == 1 {
			p.unreadable(doc.Line(i), "the line is not valid UTF-8 text")
			return
		}
		i += size
	}
}

func (p *Plan) unreadable(line int, message string) {
	p.Errors = append(p.Errors, Problem{Line: line, Message: message})
}

func (p *Plan) fail(problems ...markdown.Problem) {
	for _, problem := range problems {
		p.Errors = append(p.Errors, Problem{Line: problem.Line, Message: problem.Message})
	}
}

func (p *Plan) find(code api.FindingCode, line int, message string) {
	p.Findings = append(p.Findings, Finding{Code: code, Line: line, Message: message})
}

// collapse puts a title or a todo's text on one line, with one space between
// words.
func collapse(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
