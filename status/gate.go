package status

import (
	"path"
	"slices"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// Command is one command of a step's gate. Its repository and directory are
// written as a gate row and a relied entry record them.
type Command struct {
	// Run is the command text to execute.
	Run string
	// Repo is one of the plan's repositories.
	Repo string
	// Dir is the cleaned path from the repository's root, "." for the root.
	Dir string
	// Timeout is zero when the gate gives none (GATE-2).
	Timeout time.Duration
}

// Gate returns the commands of a step's gate: the plan's, then the step's, with
// a repeat of a command in the same repository and directory dropped (GATE-1).
// It is the one place a gate is resolved. With an error the gate is unknown,
// which is not the same as a step with no command.
func Gate(p *plan.Plan, step plan.Section) ([]Command, error) {
	switch {
	case !p.IsPlan:
		return nil, errNotAPlan
	case step.Kind != plan.SectionKindStep:
		return nil, errors.New("the section is not a step, so it has no gate")
	}
	block, problems := p.Block(step)
	if len(problems) > 0 {
		return nil, &Unreadable{Problems: problems}
	}
	var commands []Command
	for _, gate := range slices.Concat(p.Gates, block.Gates) {
		command := Command{Run: gate.Run, Repo: gate.Repo, Dir: path.Clean(gate.Dir), Timeout: gate.Timeout}
		// The parser refuses a gate with no "repo" unless the plan has exactly
		// one repository.
		if command.Repo == "" {
			command.Repo = p.Repos[0]
		}
		if !slices.ContainsFunc(commands, command.sameAs) {
			commands = append(commands, command)
		}
	}
	return commands, nil
}

func (c Command) sameAs(other Command) bool {
	return c.Run == other.Run && c.Repo == other.Repo && c.Dir == other.Dir
}
