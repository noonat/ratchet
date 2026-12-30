package plan

import (
	"path"
	"strings"
	"time"

	"github.com/noonat/ratchet/internal/markdown"
)

// Gate is one gate command, as declared.
type Gate struct {
	// Run is the command to pass to the shell.
	Run string
	// Repo names the repository, or is empty when omitted.
	Repo string
	// Dir is relative to the repository root and is empty when omitted.
	Dir string
	// Timeout is the command's declared limit and is zero when omitted.
	Timeout time.Duration
	// Line is the location of the gate entry in the original file.
	Line int
}

// gateFields are the keys of a gate written as a mapping (FMT-9).
var gateFields = []field[Gate]{
	{name: "run", required: true, read: func(g *Gate, v markdown.Value) []markdown.Problem {
		run, problems := text(v)
		g.Run = run
		return problems
	}},
	{name: "repo", read: func(g *Gate, v markdown.Value) []markdown.Problem {
		repo, problems := text(v)
		g.Repo = repo
		return problems
	}},
	{name: "dir", read: readDir},
	{name: "timeout", read: readTimeout},
}

func readDir(g *Gate, v markdown.Value) []markdown.Problem {
	dir, problems := text(v)
	if problems != nil {
		return problems
	}
	if leaves(dir) {
		return wrong(v, `"dir" has to be a folder inside the repository, not %q`, dir)
	}
	g.Dir = dir
	return nil
}

// leaves reports a path that is absolute or that goes above where it starts.
// It reads the text alone, so it does not follow links.
func leaves(p string) bool {
	clean := path.Clean(p)
	return path.IsAbs(p) || clean == ".." || strings.HasPrefix(clean, "../")
}

// ParseDuration reads a time above zero with its unit, such as 90s or 10m. It
// is the rule for every time written in a plan or a settings file (GATE-2,
// DIS-4). A bare number has no unit, which would be a guess.
func ParseDuration(s string) (time.Duration, bool) {
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, false
	}
	return d, true
}

func readTimeout(g *Gate, v markdown.Value) []markdown.Problem {
	s, problems := text(v)
	if problems != nil {
		return problems
	}
	d, ok := ParseDuration(s)
	if !ok {
		return wrong(v, `"timeout" has to be a time above zero with its unit, such as 90s or 10m, not %q`, s)
	}
	g.Timeout = d
	return nil
}

// readGates reads a list of gates, each a command or a mapping. A gate with a
// problem is left out of the list.
func readGates(v markdown.Value) ([]Gate, []markdown.Problem) {
	items, problems := v.List()
	var gates []Gate
	for _, item := range items {
		gate := Gate{Line: item.Line()}
		var found []markdown.Problem
		if item.IsMapping() {
			found = readFields(&gate, item, gateFields, item.Line())
		} else {
			gate.Run, found = text(item)
		}
		if found == nil {
			gates = append(gates, gate)
		}
		problems = append(problems, found...)
	}
	return gates, problems
}
