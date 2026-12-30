package plan

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/markdown"
)

// version is the newest format version that this Ratchet reads (FMT-1).
const version = 1

const frontMatter = "front matter"

// frontKeys is the table of FMT-2.
var frontKeys = []field[Plan]{
	{name: "ratchet", required: true, read: readVersion},
	{name: "plan", required: true, read: readID},
	{name: "repos", read: readRepos},
	{name: "gates", read: readPlanGates},
	{name: "priority", read: readPriority},
	{name: "depends_on", read: readDependsOn},
	{name: "group", read: readGroup},
}

// marksAPlan reports whether the keys make a file a plan: any key of FMT-2, or
// ratchet misspelled by one edit, by case or by separators (FMT-1). A near miss
// of another key does not, because date is close to gates and lang to plan, and
// neither does a second edit, because matches is two from ratchet.
func marksAPlan(keys []markdown.Key) bool {
	return slices.ContainsFunc(keys, func(k markdown.Key) bool {
		if slices.Contains(names(frontKeys), k.Name) {
			return true
		}
		_, near := markdown.NearMissWithin(k.Name, []string{"ratchet"}, 1)
		return near
	})
}

// meantAsAPlan reports a line that starts like a key every plan has. It decides
// for front matter that gives no mapping, such as ratchet:1, which is text.
func meantAsAPlan(content string) bool {
	read := 0
	for line := range strings.Lines(content) {
		if read++; read > markdown.OpeningLines {
			return false
		}
		if strings.HasPrefix(line, "ratchet:") || strings.HasPrefix(line, "plan:") {
			return true
		}
	}
	return false
}

// readFrontMatter classifies the file by the keys of its front matter, and
// reads the values of a plan.
func (p *Plan) readFrontMatter(content string) {
	// The content starts on the line after the first ---.
	root, broken := markdown.ParseYAML(content, 2, frontMatter)
	if broken != nil {
		p.lineID = idOfLine(content)
		// Front matter that does not parse cannot say that it is not a plan's.
		if broken.First == nil {
			p.IsPlan = true
			p.fail(*broken)
			return
		}
		root = *broken.First
	}
	keys := root.Keys()
	if !p.adopting && !marksAPlan(keys) && (root.IsMapping() || !meantAsAPlan(content)) {
		return
	}
	p.IsPlan = true

	fields := frontKeys
	if p.adopting {
		fields = optional(fields)
	}
	problems := readFields(p, root, fields, 1)
	if broken != nil {
		problems = append(problems, *broken)
	}
	p.reposKnown = broken == nil && root.IsMapping() &&
		(p.reposRead || !slices.ContainsFunc(keys, func(k markdown.Key) bool { return k.Name == "repos" }))
	if p.reposKnown {
		problems = append(problems, p.checkRepos(p.Gates)...)
	}
	// A newer format can have other keys and values, so nothing else that
	// looks wrong in it is known to be.
	if p.newer() {
		i := slices.IndexFunc(keys, func(k markdown.Key) bool { return k.Name == "ratchet" })
		problems = []markdown.Problem{{
			Line:    keys[i].Line,
			Message: fmt.Sprintf("the plan is format version %d, and this ratchet reads version %d", p.Version, p.supported),
		}}
	}
	p.fail(problems...)
}

func (p *Plan) newer() bool {
	return p.Version > p.supported
}

// readUnclosed reads a file whose first line is --- with no second one. It is
// a plan when the lines under it, up to a blank one, hold a key of one, so that
// a plan whose second --- is missing is not left out as a document. Otherwise
// the line is a thematic break.
func (p *Plan) readUnclosed(opening string) {
	keys, mapping, whole := markdown.OpeningKeys(opening)
	// Below a mistake, the keys that did parse are not all of them.
	if marksAPlan(keys) || (!mapping || !whole) && meantAsAPlan(opening) {
		p.IsPlan = true
		p.lineID = idOfLine(opening)
		p.fail(markdown.Problem{Line: 1, Message: "front matter is not closed: it needs a second --- line"})
	}
}

var planID = regexp.MustCompile(`^p-[0-9a-f]{8}$`)

// IsID reports text that has the form of a plan ID (ID-1).
func IsID(text string) bool {
	return planID.MatchString(text)
}

// ScopeID returns the ID that the plan is found by among other plans, which is
// its ID, or, when the front matter gave none, the one on its single top-level
// plan line. The second is for matching alone: without it, a plan whose front
// matter does not parse would be reported as one that does not exist, and a
// copy of it would go unnoticed.
func (p *Plan) ScopeID() string {
	return cmp.Or(p.ID, p.lineID)
}

var planLine = regexp.MustCompile(`^plan: (p-[0-9a-f]{8})(?:[ \t]+#.*|[ \t]*)$`)

// idOfLine returns the ID of the single line that starts with "plan:", and ""
// when there is none or more than one.
func idOfLine(content string) string {
	var found []string
	for line := range strings.Lines(content) {
		if strings.HasPrefix(line, "plan:") {
			found = append(found, strings.TrimRight(line, "\n"))
		}
	}
	if len(found) != 1 {
		return ""
	}
	if match := planLine.FindStringSubmatch(found[0]); match != nil {
		return match[1]
	}
	return ""
}

var priorities = []Priority{PriorityP0, PriorityP1, PriorityP2, PriorityP3}

func readVersion(p *Plan, v markdown.Value) []markdown.Problem {
	n, problem := v.Int()
	if problem != nil {
		return []markdown.Problem{*problem}
	}
	if n < 1 {
		return wrong(v, `"ratchet" has to be a format version from 1, not %d`, n)
	}
	p.Version = n
	return nil
}

func readID(p *Plan, v markdown.Value) []markdown.Problem {
	id, problems := text(v)
	if problems != nil {
		return problems
	}
	if !planID.MatchString(id) {
		return wrong(v, `"plan" has to be p- and 8 lowercase hex characters, not %q`, id)
	}
	p.ID = id
	return nil
}

func readRepos(p *Plan, v markdown.Value) []markdown.Problem {
	problems := eachText(v, func(item markdown.Value, name string) []markdown.Problem {
		if slices.Contains(p.Repos, name) {
			return wrong(item, `"repos" names %q twice`, name)
		}
		p.Repos = append(p.Repos, name)
		return nil
	})
	p.reposRead = problems == nil
	return problems
}

func readPlanGates(p *Plan, v markdown.Value) []markdown.Problem {
	gates, problems := readGates(v)
	p.Gates = gates
	return problems
}

func readPriority(p *Plan, v markdown.Value) []markdown.Problem {
	level, problems := text(v)
	if problems != nil {
		return problems
	}
	if !slices.Contains(priorities, Priority(level)) {
		return wrong(v, `"priority" has to be P0, P1, P2 or P3, not %q`, level)
	}
	p.Priority = Priority(level)
	return nil
}

// readDependsOn keeps an entry that is not a plan ID, so that a caller with a
// scope can say which plan it was meant to be (ORD-8).
func readDependsOn(p *Plan, v markdown.Value) []markdown.Problem {
	return eachText(v, func(item markdown.Value, id string) []markdown.Problem {
		p.DependsOn = append(p.DependsOn, Dependency{ID: id, Line: item.Line()})
		if !planID.MatchString(id) {
			return wrong(item, `an item of "depends_on" has to be a plan ID, not %q`, id)
		}
		return nil
	})
}

func readGroup(p *Plan, v markdown.Value) []markdown.Problem {
	group, problems := text(v)
	p.Group, p.GroupLine = group, v.Line()
	return problems
}
