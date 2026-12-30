package cli

import (
	"strings"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/term"
	"github.com/noonat/ratchet/plan"
)

// The variables that mark a process as an agent's.
const (
	claudeCodePrefix = "CLAUDECODE="
	ratchetByPrefix  = "RATCHET_BY="
)

// caller says who ran the command (STA-3). by and via are the values of the
// flags. A user is only what nothing marks as an agent and has a terminal, so
// that the usual mistake records an agent.
func caller(p Process, by, via string) engine.Caller {
	c := engine.Caller{By: plan.Role(by), Via: via, ByGiven: by != ""}
	if by != "" {
		return c
	}
	c.By = plan.RoleAgent
	for _, v := range p.Env {
		if strings.HasPrefix(v, claudeCodePrefix) || strings.HasPrefix(v, ratchetByPrefix) {
			return c
		}
	}
	if term.IsTerminal(p.Stdin) {
		c.By = plan.RoleUser
	}
	return c
}
