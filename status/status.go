// Package status computes what a plan's content means: each step's gate and
// status, whether each close is backed, the plan's approval and work, the
// hashes of a ready mark, and its dependencies. It takes plans as content or
// parsed, returns values, and reads no file (ENG-18).
package status

import (
	"fmt"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// Unreadable is why a plan's status, or a step's gate, cannot be known
// (FMT-10).
type Unreadable struct {
	// Problems lists the parse or validation failures that prevented the result.
	Problems []plan.Problem
}

func (u *Unreadable) Error() string {
	lines := make([]string, len(u.Problems))
	for i, problem := range u.Problems {
		lines[i] = fmt.Sprintf("line %d: %s", problem.Line, problem.Message)
	}
	return strings.Join(lines, "; ")
}

var errNotAPlan = errors.New("the file is not a plan")
