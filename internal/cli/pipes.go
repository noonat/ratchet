package cli

import (
	"context"
	"io"
	"sync/atomic"
	"syscall"

	"github.com/noonat/ratchet/internal/errors"
)

// streams are the standard output and standard error of a run of the command
// line, and what became of their readers.
type streams struct {
	// broken is a stream whose reader was gone when it was written to.
	broken atomic.Pointer[pipeWriter]
	// release is set while a write to a closed pipe is kept from ending the
	// process.
	release func()
}

// pipeWriter is one of the two streams.
type pipeWriter struct {
	under   io.Writer
	streams *streams
}

func (w *pipeWriter) Write(b []byte) (int, error) {
	n, err := w.under.Write(b)
	if errors.Is(err, syscall.EPIPE) {
		w.streams.broken.Store(w)
	}
	return n, err //nolint:wrapcheck // A writer's error is what its caller matches.
}

// Fd is that of the stream below, by which a terminal is told.
func (w *pipeWriter) Fd() uintptr {
	if file, ok := w.under.(interface{ Fd() uintptr }); ok {
		return file.Fd()
	}
	return ^uintptr(0)
}

// duringGate readies the process for a gate's commands, and every command that
// runs a gate calls it first. The commands are in process groups of their own,
// so whatever ends Ratchet leaves them running and their rows unwritten. A
// signal to stop therefore cancels the returned context, and a write to a closed
// pipe returns an error instead of ending the process until the run of the
// command line ends (GATE-6). The function returned ends the wait for a signal.
func duringGate(ctx context.Context, p Process) (context.Context, context.CancelFunc) {
	if p.HoldPipes != nil && p.streams.release == nil {
		p.streams.release = p.HoldPipes()
	}
	if p.Interrupt == nil {
		return ctx, func() {}
	}
	return p.Interrupt()
}

// end ends the process as the write to a closed pipe would have, if one was held
// back. The runtime does that for a write to standard output or standard error
// once the signal is no longer asked for, so the stream is written to again. It
// returns when nothing was held back.
func (s *streams) end() {
	if s.release == nil {
		return
	}
	s.release()
	if w := s.broken.Load(); w != nil {
		_, _ = w.under.Write([]byte("\n"))
	}
}
