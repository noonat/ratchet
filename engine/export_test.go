package engine

import (
	"context"

	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/scope"
)

// Change sends a change of a file through the path that the commands take.
func (e Engine) Change(ctx context.Context, q scope.Request, file string, change files.ChangeFunc) error {
	r, err := e.open(q)
	if err != nil {
		return err
	}
	return e.change(ctx, r, file, false, change)
}

// WithWriter returns the engine with w in place of the writer of its files, so
// that a test can act during a write or make a flush fail.
func WithWriter(e Engine, w files.Writer) Engine {
	e.writer = w
	return e
}

// WithStarter returns the engine with s to start the commands of a gate.
func WithStarter(e Engine, s gate.Starter) Engine {
	e.starter = s
	return e
}
