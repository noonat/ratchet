package plan

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/markdown"
)

// Block is what a step's block declares (FMT-9).
type Block struct {
	// Line is the line of the fence, and 0 for a step with no block.
	Line int
	// Gates are the checks declared for this step.
	Gates []Gate
	// Acks are the acknowledgments required for this step.
	Acks []Ack
	// Files are the only files an executor may change in this step (LOC-3).
	Files []Path
	// Reads are the files an executor reads for this step (LOC-3).
	Reads []Path
	// AfterLanding marks a step that runs after the plan's work is merged.
	AfterLanding bool
}

// Ack is an ack that a step needs.
type Ack struct {
	// Name identifies the acknowledgment in the record.
	Name string
	// Claim is the text that must be acknowledged.
	Claim string
	// Line is the line where the acknowledgment is declared.
	Line int
}

// Path is a file in one of the plan's repositories.
type Path struct {
	// Repo is the name of the repository containing the file.
	Repo string
	// File is the path from the repository's root, cleaned.
	File string
	// Line is the line where the path is declared.
	Line int
}

func (p Path) String() string {
	return strings.TrimSuffix(p.Repo+"/"+p.File, "/")
}

// Block returns what a step's block declares, or why it cannot be known: an
// error that makes the plan unreadable, a block above the first step, or one of
// the step's own (FMT-10). With an error the block is empty, so a caller has to
// read the errors to tell a gate that is unknown from no gate (GATE-1).
func (p *Plan) Block(step Section) (Block, []Problem) {
	problems := slices.Concat(p.Errors, p.AboveSteps, step.Errors)
	if len(problems) > 0 {
		return Block{}, problems
	}
	return step.block, nil
}

const (
	blockName = "the step block"
	blockInfo = "ratchet"
)

// stepFence is a step block, with the index of its section, which is -1 above
// the first one.
type stepFence struct {
	section int
	block   *markdown.Block
}

// hiddenFences makes the plan unreadable for code that hides a part of it: a
// fenced block that was not closed where its author meant, a line that opens a
// ratchet fence and that the parser read as something else, and a fence or HTML
// block with no end of its own (FMT-10).
func (p *Plan) hiddenFences(doc *markdown.Document) {
	openings := map[int]markdown.FenceLine{}
	for _, line := range doc.FenceLines {
		openings[line.Line] = line
	}
	opened := map[int]struct{}{}
	var code []*markdown.Block
	var walk func(blocks []*markdown.Block)
	walk = func(blocks []*markdown.Block) {
		for _, b := range blocks {
			switch b.Kind {
			case markdown.KindFencedCode:
				opened[b.Line] = struct{}{}
				code = append(code, b)
			case markdown.KindIndentedCode, markdown.KindHTML:
				code = append(code, b)
			}
			walk(b.Children)
		}
	}
	walk(doc.Blocks)

	for _, line := range doc.FenceLines {
		if _, ok := opened[line.Line]; ok {
			continue
		}
		i := slices.IndexFunc(code, func(b *markdown.Block) bool {
			return b.Line <= line.Line && line.Line <= doc.Line(b.End)
		})
		if i >= 0 && code[i].Kind == markdown.KindFencedCode && forgotten(code[i], openings[code[i].Line], line.Line) {
			p.unreadable(line.Line, fmt.Sprintf("this line opens a fence inside the block that opens at line %d, "+
				"which was not closed before it; close that block, or give it a longer fence", code[i].Line))
			continue
		}
		stepBlock, record := fenceName(line.Info)
		if !stepBlock && !record {
			continue
		}
		switch {
		case i < 0:
		// Indented code and HTML hold no fences (FMT-9).
		case code[i].Kind != markdown.KindFencedCode:
			continue
		// A fence of the other character, or a longer one, is how a plan shows
		// an example.
		case openings[code[i].Line].Char != line.Char || openings[code[i].Line].Length > line.Length:
			continue
		}
		p.unreadable(line.Line, "this line opens a ratchet fence, and is read as other text; "+
			"close the block before it, or show an example inside a longer fence")
	}

	// An unclosed block ends where the file or a list or a quote does, so what
	// follows its opening line may be todos and gates that were never meant to
	// be its content. It is a mistake at any depth and whatever it holds.
	for _, b := range code {
		if b.Closed || b.Kind == markdown.KindIndentedCode {
			continue
		}
		what := "closing line"
		if b.Kind == markdown.KindHTML {
			what = "end marker"
		}
		p.unreadable(b.Line, fmt.Sprintf("the block that opens at line %d has no %s, "+
			"so where it ends is a guess; add one", b.Line, what))
	}
}

// forgotten reports a content line of the block that opens a fence of the same
// character, at least as long, with an info string. A nested example needs a
// longer or another fence around it, because its closing line would end this
// one, so such a line is where the next block was meant to start.
func forgotten(block *markdown.Block, opening markdown.FenceLine, line int) bool {
	i := line - block.Line - 1
	if i < 0 || i >= len(block.Lines) {
		return false
	}
	f, ok := markdown.ContentFence(block.Lines[i].Text)
	return ok && f.Info != "" && f.Char == opening.Char && f.Length >= opening.Length
}

// fenceName reads what an info string says a block is, or was meant to be: a
// step block, the record or neither. A fence meant as one and misspelled is an
// error, since it would otherwise be code that nothing reads (FMT-9).
func fenceName(info string) (stepBlock, record bool) {
	notLetter := func(r rune) bool { return !unicode.IsLetter(r) }
	word := strings.TrimLeftFunc(info, notLetter)
	if end := strings.IndexFunc(word, func(r rune) bool { return notLetter(r) && r != '-' && r != '_' }); end >= 0 {
		word = word[:end]
	}
	if _, near := markdown.NearMissWithin(word, []string{recordInfo}, 1); near {
		return false, true
	}
	word, _, _ = strings.Cut(word, "-")
	word, _, _ = strings.Cut(word, "_")
	if _, near := markdown.NearMissWithin(word, []string{blockInfo}, 1); near {
		return true, false
	}
	// Either name after another word, as in yaml ratchet, was meant too.
	for _, later := range strings.Fields(info) {
		later = strings.ToLower(strings.TrimFunc(later, notLetter))
		if later == blockInfo || later == recordInfo {
			return later == blockInfo, later == recordInfo
		}
	}
	return false, false
}

// fences returns the fenced blocks in b, or b itself, that pick chooses.
func fences(b *markdown.Block, pick func(info string) bool) []*markdown.Block {
	var found []*markdown.Block
	if b.Kind == markdown.KindFencedCode && pick(b.Info) {
		found = append(found, b)
	}
	for _, child := range b.Children {
		found = append(found, fences(child, pick)...)
	}
	return found
}

// stepFences returns the fenced blocks in b, or b itself, whose info string
// says they are step blocks. One in a list or a quote counts too: gates that
// are in the file are never left out silently.
func stepFences(b *markdown.Block) []*markdown.Block {
	return fences(b, func(info string) bool {
		stepBlock, _ := fenceName(info)
		return stepBlock
	})
}

// readBlocks gives each step block its place (FMT-10), and reads the one that
// is a step's.
func (p *Plan) readBlocks(fences []stepFence) {
	first := slices.IndexFunc(p.Sections, func(s Section) bool { return s.Kind == SectionKindStep })
	seen := map[int]struct{}{}
	for _, f := range fences {
		line := f.block.Line
		var section *Section
		if f.section >= 0 {
			section = &p.Sections[f.section]
		}
		switch {
		// A newer format can place its blocks in other ways, and the plan is
		// unreadable already.
		case p.newer():
		// A block in the Decisions section is an example, wherever the section
		// is, and the ready hashes leave it out (FMT-10, STA-9).
		case section != nil && section.Kind == SectionKindDecisions:
		case first < 0 || f.section < first:
			p.AboveSteps = append(p.AboveSteps, Problem{
				Line:    line,
				Message: "a step block above the first step belongs to no step, so no step's gate is known",
			})
		case section.Kind != SectionKindStep:
			p.find(
				api.FindingCodeBlockOutsideStep,
				line,
				"a step block in a section with no todo belongs to no step, so its gates never run",
			)
		default:
			_, duplicate := seen[f.section]
			problem := ""
			switch {
			case f.block.Info != blockInfo:
				problem = fmt.Sprintf("a step block's fence says ratchet and nothing else, not %q", f.block.Info)
			case line > section.Todos[0].Line:
				problem = "a step block comes before the step's first todo"
			case duplicate:
				problem = "the step has a second step block"
			}
			seen[f.section] = struct{}{}
			if problem != "" {
				section.Errors = append(section.Errors, Problem{Line: line, Message: problem})
				continue
			}
			block, problems := p.parseBlock(f.block)
			section.block = block
			for _, found := range problems {
				section.Errors = append(section.Errors, Problem{Line: found.Line, Message: found.Message})
			}
		}
	}
}

var blockFields = []field[Block]{
	{
		name: "gates",
		read: func(b *Block, v markdown.Value) []markdown.Problem {
			gates, problems := readGates(v)
			b.Gates = gates
			return problems
		},
	},
	{
		name: "acks",
		read: readAcks,
	},
	{
		name: "files",
		read: func(b *Block, v markdown.Value) []markdown.Problem {
			return readPaths(&b.Files, v)
		},
	},
	{
		name: "reads",
		read: func(b *Block, v markdown.Value) []markdown.Problem {
			return readPaths(&b.Reads, v)
		},
	},
	{
		name: "after_landing",
		read: func(b *Block, v markdown.Value) []markdown.Problem {
			after, problem := v.Bool()
			if problem != nil {
				return []markdown.Problem{*problem}
			}
			b.AfterLanding = after
			return nil
		},
	},
}

var ackFields = []field[Ack]{
	{
		name:     "name",
		required: true,
		read: func(a *Ack, v markdown.Value) []markdown.Problem {
			name, problems := text(v)
			a.Name = name
			return problems
		},
	},
	{
		name: "claim",
		read: func(a *Ack, v markdown.Value) []markdown.Problem {
			claim, problems := text(v)
			a.Claim = claim
			return problems
		},
	},
}

// readAcks reads a list of acks, each a name or a mapping.
func readAcks(b *Block, v markdown.Value) []markdown.Problem {
	items, problems := v.List()
	for _, item := range items {
		ack := Ack{Line: item.Line()}
		var found []markdown.Problem
		if item.IsMapping() {
			found = readFields(&ack, item, ackFields, item.Line())
		} else {
			ack.Name, found = text(item)
		}
		if found == nil {
			if slices.ContainsFunc(b.Acks, func(a Ack) bool { return a.Name == ack.Name }) {
				found = wrong(item, "the step names the ack %q twice", ack.Name)
			}
			b.Acks = append(b.Acks, ack)
		}
		problems = append(problems, found...)
	}
	return problems
}

// readPaths reads a list of paths. Whether the first part of one is a
// repository's name is checked with the gates' (checkRepos).
func readPaths(into *[]Path, v markdown.Value) []markdown.Problem {
	return eachText(v, func(item markdown.Value, s string) []markdown.Problem {
		repo, file, _ := strings.Cut(s, "/")
		if leaves(s) || file != "" && leaves(file) {
			return wrong(item, "%q is not a path inside a repository", s)
		}
		if file = path.Clean(file); file == "." {
			file = ""
		}
		*into = append(*into, Path{Repo: repo, File: file, Line: item.Line()})
		return nil
	})
}

// parseBlock reads the content of a step block.
func (p *Plan) parseBlock(fence *markdown.Block) (Block, []markdown.Problem) {
	// A marker can be valid YAML: ======= below a command is read as part of it.
	for i, line := range fence.Lines {
		if isConflictMarker(line.Text) {
			return Block{}, []markdown.Problem{{Line: fence.Line + 1 + i, Message: "a merge conflict marker in the step block"}}
		}
	}
	// The content starts on the line after the fence.
	root, broken := markdown.ParseYAML(fence.Content(), fence.Line+1, blockName)
	if broken != nil {
		return Block{}, []markdown.Problem{*broken}
	}
	block := Block{Line: fence.Line}
	problems := readFields(&block, root, blockFields, fence.Line)
	for _, file := range slices.Concat(block.Files, block.Reads) {
		// A first part that is no repository's name is said by checkRepos.
		if file.File == "" && (len(p.Repos) == 0 || slices.Contains(p.Repos, file.Repo)) {
			problems = append(problems, markdown.Problem{
				Line:    file.Line,
				Message: fmt.Sprintf("%q names no file: a path is a repository's name, a / and a file%s", file, p.repoList()),
			})
		}
	}
	if p.reposKnown {
		problems = append(problems, p.checkRepos(block.Gates, block.Files, block.Reads)...)
	}
	for _, read := range block.Reads {
		if slices.ContainsFunc(block.Files, func(f Path) bool { return f.Repo == read.Repo && f.File == read.File }) {
			problems = append(problems, markdown.Problem{
				Line:    read.Line,
				Message: fmt.Sprintf(`%q is in both "files" and "reads"`, read),
			})
		}
	}
	slices.SortStableFunc(problems, func(a, b markdown.Problem) int { return a.Line - b.Line })
	return block, problems
}

func (p *Plan) repoList() string {
	if len(p.Repos) == 0 {
		return ""
	}
	return "; the plan's repositories are " + strings.Join(p.Repos, ", ")
}

// checkRepos checks the names of repositories in gates and paths against the
// plan's. A plan with no list of them has one error for it instead, from
// requireRepos.
func (p *Plan) checkRepos(gates []Gate, paths ...[]Path) []markdown.Problem {
	if len(p.Repos) == 0 {
		return nil
	}
	var problems []markdown.Problem
	report := func(line int, format string, args ...any) {
		problems = append(problems, markdown.Problem{Line: line, Message: fmt.Sprintf(format, args...) + p.repoList()})
	}
	for _, g := range gates {
		switch {
		case g.Repo == "" && len(p.Repos) > 1:
			report(g.Line, `the gate %q needs a "repo", because the plan names more than one`, g.Run)
		case g.Repo != "" && !slices.Contains(p.Repos, g.Repo):
			report(g.Line, `a gate's "repo" is %q, which is not one of the plan's`, g.Repo)
		}
	}
	for _, file := range slices.Concat(paths...) {
		if !slices.Contains(p.Repos, file.Repo) {
			report(file.Line, "%q does not start with the name of one of the plan's repositories", file)
		}
	}
	return problems
}

// requireRepos reports a plan that has a gate or a path and names no
// repository, once, at the first line that needs one. The key is missing from
// the front matter, so the plan is unreadable.
func (p *Plan) requireRepos() {
	if len(p.Repos) > 0 || !p.reposKnown || p.newer() {
		return
	}
	var lines []int
	need := func(gates []Gate, paths ...[]Path) {
		for _, g := range gates {
			lines = append(lines, g.Line)
		}
		for _, file := range slices.Concat(paths...) {
			lines = append(lines, file.Line)
		}
	}
	need(p.Gates)
	for _, s := range p.Sections {
		need(s.block.Gates, s.block.Files, s.block.Reads)
	}
	if len(lines) > 0 {
		p.frontBroken = true
		p.Errors = append(p.Errors, Problem{
			Line:    slices.Min(lines),
			Message: `the plan has a gate or a path, so its front matter needs "repos" to name the repositories`,
		})
	}
}
