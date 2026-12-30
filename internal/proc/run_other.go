//go:build !linux && !darwin

package proc

import (
	"context"

	"github.com/noonat/ratchet/internal/errors"
)

// run has no process groups to stop a child with on this platform, which
// Ratchet does not target.
func run(context.Context, Cmd) (Result, error) {
	return Result{}, errors.New("Ratchet starts no process on this platform")
}
