package gate

import (
	"io"
	"os"
	"syscall"

	"github.com/noonat/ratchet/internal/errors"
)

// FailLogWrites makes one write to the log fail, after that many, as on a disk
// that is full for a moment.
func FailLogWrites(l *Log, after int) {
	l.wrap = func(w io.Writer) io.Writer { return &failing{w: w, left: after} }
}

type failing struct {
	w    io.Writer
	left int
}

func (f *failing) Write(p []byte) (int, error) {
	f.left--
	if f.left == -1 {
		return 0, errors.New("no space left on device")
	}
	return f.w.Write(p)
}

// NameLogs gives the random part of each log's name in turn.
func NameLogs(l *Log, suffixes ...string) {
	l.suffix = func() string {
		next := suffixes[0]
		suffixes = suffixes[1:]
		return next
	}
}

// LineCost is what a line of that text counts against the backlog.
func LineCost(text string) int {
	return cost(text)
}

// Shift drops the first element of a queue of lines.
func Shift(lines []string) []string { return shift(lines) }

// HoldLog keeps a second descriptor of the log that is opened, as a process has
// between its fork and its exec, until release is called.
func HoldLog(l *Log) (release func()) {
	held := -1
	l.wrap = func(w io.Writer) io.Writer {
		if file, ok := w.(*os.File); ok {
			held, _ = syscall.Dup(int(file.Fd()))
		}
		return w
	}
	return func() {
		if held >= 0 {
			_ = syscall.Close(held)
		}
	}
}
