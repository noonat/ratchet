package gate

import (
	"fmt"
	"strings"
	"sync"
	"syscall"

	"github.com/noonat/ratchet/internal/proc"
)

// recorder takes a gate's lines to its log and to the caller. Either can be
// missing.
type recorder struct {
	log      *logWriter
	delivery *delivery
}

func (r recorder) line(l Line) {
	if r.log != nil {
		r.log.line(l)
	}
	if r.delivery != nil {
		r.delivery.line(l)
	}
}

// logPath is the path of the gate's log, which does not change once the log is
// open.
func (r recorder) logPath() string {
	if r.log == nil {
		return ""
	}
	return r.log.path
}

// narrate records a line of Ratchet's own.
func (r recorder) narrate(format string, args ...any) {
	r.line(Line{Stream: StreamRatchet, Text: clean([]byte(fmt.Sprintf(format, args...)))})
}

// report gives a command's result to the caller.
func (r recorder) report(index int, result Result) {
	if r.delivery != nil {
		r.delivery.result(index, result)
	}
}

// commandOutput takes what one command writes, to the recorder and to the tail.
type commandOutput struct {
	out splitter
	err splitter
	// mu keeps the lines of the two streams in one order everywhere.
	mu   sync.Mutex
	tail tail
}

// output returns the writers of the command with that number.
func (r recorder) output(number int) *commandOutput {
	o := &commandOutput{}
	emit := func(stream Stream) func([]byte, bool) {
		return func(raw []byte, continued bool) {
			text := clean(raw)
			o.mu.Lock()
			defer o.mu.Unlock()
			o.tail.add(stream, text, continued)
			r.line(Line{Command: number, Stream: stream, Text: text})
		}
	}
	o.out.emit, o.err.emit = emit(StreamOut), emit(StreamErr)
	return o
}

// ids writes process IDs apart by spaces.
func ids(pids []int) string {
	return strings.Trim(fmt.Sprint(pids), "[]")
}

// ended records what follows the output of a command that was tried.
func (r recorder) ended(number int, result Result) {
	if r.log != nil {
		r.log.end(number)
	}
	switch {
	case result.Broken != "":
		r.narrate("command %d is a broken gate: %s", number, result.Broken)
	case result.Outcome == OutcomeTimedOut:
		r.narrate("command %d timed out after %s", number, result.Command.timeout())
	case result.Outcome == OutcomeCanceled:
		r.narrate("command %d was canceled", number)
	case result.End == proc.EndExited && result.Code > exitSignaled && signalNames[syscall.Signal(result.Code-exitSignaled)] != "":
		r.narrate(
			"command %d exited %d, which a shell gives for a command that %s ended",
			number,
			result.Code,
			signalName(syscall.Signal(result.Code-exitSignaled)),
		)
	}
	if len(result.Stopped) > 0 {
		r.narrate("command %d left processes running, which were stopped: %s", number, ids(result.Stopped))
	}
	if len(result.Left) > 0 {
		r.narrate("command %d left processes running after SIGKILL: %s", number, ids(result.Left))
	}
	switch {
	case result.Held:
		r.narrate(
			"command %d left a process holding its output open, so some of it can be missing: %s",
			number,
			strings.Join(result.Holders, ", "),
		)
	case result.Cut:
		r.narrate("some output of command %d was lost at the limit of its stop", number)
	case result.End != 0 && result.End != proc.EndCanceled && result.Err != nil:
		r.narrate("command %d: %s", number, result.Err)
	}
}
