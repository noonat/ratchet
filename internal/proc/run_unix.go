//go:build linux || darwin

package proc

import (
	"context"
	"io"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

func run(ctx context.Context, c Cmd) (Result, error) {
	return runWith(ctx, c, finder{marked: marked, signal: signalMarked})
}

// runWith is run with the way marked processes are found and signaled, which a
// test replaces.
func runWith(ctx context.Context, c Cmd, f finder) (result Result, err error) {
	// mark is what the child gets, and sweep is the mark whose processes are
	// stopped.
	mark, sweep := "", ""
	if c.Mark || c.Track {
		mark = newMark()
	}
	if c.Mark {
		sweep = mark
	}
	cmd := c.command(mark)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	s, err := c.streams(cmd)
	if err != nil {
		return Result{}, err
	}
	err = cmd.Start()
	s.closeChildEnds()
	if err != nil {
		s.abandon()
		return Result{}, errors.Wrapf(err, "starting %s", c.Path)
	}
	s.copy()

	// The group's id is the child's own process id, because of Setpgid. The
	// child is waited for only after the last signal to its group: until then its
	// id cannot be given to another process or group.
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	var waitErr error
	reaped := false
	go func() {
		defer close(exited)
		if awaitExit(pid) != nil {
			// Without a way to see the exit, waiting for it is all there is.
			waitErr, reaped = cmd.Wait(), true
		}
	}()

	var timeout <-chan time.Time
	if c.TimeoutDuration > 0 {
		timer := time.NewTimer(c.TimeoutDuration)
		defer timer.Stop()
		timeout = timer.C
	}

	var stopErr error
	// end is when a stop that began now gives up on the output, whatever the
	// caller's Write takes: the stop has one limit.
	end := func() time.Time { return time.Now().Add(c.killAfterDuration() + killWaitDuration) }
	var cutoff time.Time
	stopped := End(0)
	select {
	case <-exited:
	case <-ctx.Done():
		stopped = EndCanceled
	case <-timeout:
		stopped = EndTimedOut
	}
	// A child that exited before anything was sent keeps its status, though the
	// context may have ended at the same moment.
	if stopped != 0 && hasExited(pid) {
		select {
		case <-exited:
			stopped = 0
		case <-time.After(killWaitDuration):
		}
	}
	switch {
	case stopped != 0:
		cutoff = end()
		result.Left, stopErr = f.stop(pid, sweep, c.killAfterDuration())
		select {
		case <-exited:
		case <-time.After(killWaitDuration):
			// It has had SIGKILL, and is stuck in the kernel. It is waited for
			// whenever it ends.
			go func() {
				<-exited
				if !reaped {
					_ = cmd.Wait()
				}
			}()
			s.cut()
			result.End = stopped
			if !slices.Contains(result.Left, pid) {
				result.Left = append(result.Left, pid)
			}
			return result, stopErr
		}
		// What is left in the pipes is read, within the same stop.
		s.limit(killWaitDuration)
		s.cutAt(cutoff)
	default:
		if sweep != "" {
			signaled := map[int]struct{}{}
			recording := f
			recording.signal = func(pid int, mark string, sig syscall.Signal) (bool, error) {
				sent, err := f.signal(pid, mark, sig)
				if sent {
					signaled[pid] = struct{}{}
				}
				return sent, err
			}
			result.Left, stopErr = recording.stop(0, sweep, c.killAfterDuration())
			result.Stopped = slices.Sorted(maps.Keys(signaled))
		}
		// A process that outlived the child can hold the pipes open, so the
		// wait for them has a limit.
		s.limit(c.killAfterDuration())
	}

	// After a timeout or a cancel the group is stopped already, and the context
	// has nothing more to end.
	var canceled <-chan struct{}
	if stopped == 0 {
		canceled = ctx.Done()
	}
	select {
	case <-s.done:
	default:
		select {
		case <-s.done:
		case <-canceled:
			// The child's status stands. What holds its output is stopped as
			// far as its group and its mark reach.
			cutoff = end()
			// As on a stop of the child, the output is read without a limit
			// while the stop runs, and the limits are set after it, so that what
			// is written meanwhile is read however long the scans take.
			s.lift()
			left, err := f.stop(pid, sweep, c.killAfterDuration())
			result.Left = append(result.Left, left...)
			if stopErr == nil {
				stopErr = err
			}
			s.limit(killWaitDuration)
			s.cutAt(cutoff)
			<-s.done
		}
	}
	held := s.held.Load()
	if held {
		result.Holders = holders(mark)
	}
	s.cut()

	if !reaped {
		waitErr = cmd.Wait()
	}
	result.End = stopped
	if stopped == 0 {
		var exit *exec.ExitError
		if waitErr != nil && !errors.As(waitErr, &exit) {
			return result, errors.Wrapf(waitErr, "waiting for %s", c.Path)
		}
		status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
		switch {
		case ok && status.Signaled():
			result.End, result.Signal = EndSignaled, status.Signal()
		default:
			result.End, result.Code = EndExited, cmd.ProcessState.ExitCode()
		}
	}
	var unread, short error
	if held {
		unread = ErrOutputHeld
	}
	if s.short.Load() {
		short = ErrOutputCut
	}
	// Each failure can be looked for, so that none hides another.
	return result, errors.Join(stopErr, s.err(), unread, short)
}

// streams holds proc's ends of the child's pipes. proc makes them itself,
// because exec.Cmd.Wait would wait for every process that holds one, and a
// process left behind is stopped only after Wait returns.
type streams struct {
	// child holds the ends the child gets, and mine those proc reads or writes.
	child   []*os.File
	mine    []*os.File
	copiers []func()
	// done is closed when every output copier has returned.
	done    chan struct{}
	outputs []*output
	// held is set when a copier gave up with its pipe still open and empty, and
	// short when the time of a stop ran out on one.
	held  atomic.Bool
	short atomic.Bool
	read  chan error
	input chan error
}

func (c Cmd) streams(cmd *exec.Cmd) (*streams, error) {
	s := &streams{done: make(chan struct{}), read: make(chan error, 2), input: make(chan error, 1)}
	pipe := func() (*os.File, *os.File, error) {
		r, w, err := os.Pipe()
		if err != nil {
			s.closeChildEnds()
			s.abandon()
			return nil, nil, errors.Wrap(err, "making a pipe for a command")
		}
		return r, w, nil
	}

	finished := make(chan struct{}, 2)
	output := func(to io.Writer) (*os.File, error) {
		r, w, err := pipe()
		if err != nil {
			return nil, err
		}
		s.child, s.mine = append(s.child, w), append(s.mine, r)
		o := &output{from: r}
		s.outputs = append(s.outputs, o)
		s.copiers = append(s.copiers, func() {
			ending, err := o.drain(to)
			switch ending {
			case outputEndHeld:
				s.held.Store(true)
			case outputEndCut:
				s.short.Store(true)
			case outputEndWhole:
			}
			s.read <- err
			finished <- struct{}{}
		})
		return w, nil
	}

	if f, ok := c.stdinFile(); ok {
		if f != nil {
			cmd.Stdin = f
		}
	} else {
		r, w, err := pipe()
		if err != nil {
			return nil, err
		}
		s.child, s.mine = append(s.child, r), append(s.mine, w)
		cmd.Stdin = r
		s.copiers = append(s.copiers, func() { feed(w, c.Stdin, s.input) })
	}
	if c.Stdout != nil {
		w, err := output(c.Stdout)
		if err != nil {
			return nil, err
		}
		cmd.Stdout = w
	}
	switch {
	case c.Stderr == nil:
	// One pipe for one writer, so that it has one caller.
	case c.Stdout != nil && same(c.Stdout, c.Stderr):
		cmd.Stderr = cmd.Stdout
	default:
		w, err := output(c.Stderr)
		if err != nil {
			return nil, err
		}
		cmd.Stderr = w
	}

	n := len(s.outputs)
	s.copiers = append(s.copiers, func() {
		for range n {
			<-finished
		}
		close(s.done)
	})
	return s, nil
}

func same(a, b io.Writer) bool {
	// Comparing two values that have no equality panics, also when they are
	// inside an interface in a struct.
	return reflect.ValueOf(a).Comparable() && a == b
}

// drainMaxBytes is how much is read from a pipe after its limit is set. A pipe holds
// far less, so more is written by a process that is still running.
const drainMaxBytes = 16 * 1024 * 1024

// output is one pipe that a copier reads. Once its limit is set, the copier gives
// up after it has waited that long in Read, in all. The time in the caller's
// Write does not count, so that a slow caller loses nothing.
type output struct {
	from *os.File

	mu      sync.Mutex
	limited bool
	// cutoff, when set, is when the copier gives up, however much of its budget
	// is left.
	cutoff time.Time
	// budget is the waiting that is left, and since when the current Read's
	// counts from.
	budgetDuration time.Duration
	since          time.Time
	read           int
	// late says that the cutoff had passed when the current Read began, so that
	// its failure says nothing about the pipe.
	late bool
}

// outputEnd is how the reading of a pipe ended.
type outputEnd int

const (
	outputEndWhole outputEnd = iota
	// outputEndHeld is a pipe that stayed open for as long as it was waited for,
	// or that was written to without end.
	outputEndHeld
	// outputEndCut is a pipe that was given up on because the time of a stop ran
	// out elsewhere.
	outputEndCut
)

// limit sets or replaces how long the copier still waits for output.
func (o *output) limit(budget time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.limited, o.budgetDuration, o.since = true, budget, time.Now()
	// This reaches a Read that is waiting now.
	o.deadline()
}

// deadline ends the current Read, or the next, when the budget or the time runs
// out. A pipe takes a deadline. The caller holds the lock.
func (o *output) deadline() {
	at := o.since.Add(o.budgetDuration)
	if !o.cutoff.IsZero() && o.cutoff.Before(at) {
		at = o.cutoff
	}
	_ = o.from.SetReadDeadline(at)
}

func (o *output) begin() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.since = time.Now()
	o.late = !o.cutoff.IsZero() && !o.since.Before(o.cutoff)
	if o.limited {
		o.deadline()
	}
}

// end charges the Read's wait, and reports whether too much has been read and
// whether the Read began after the cutoff.
func (o *output) end(n int) (tooMuch, late bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.limited {
		return false, false
	}
	o.budgetDuration -= time.Since(o.since)
	o.read += n
	return o.read > drainMaxBytes, o.late
}

// drain copies the pipe to the writer until the pipe ends, the limit is reached
// or proc closes it, and reports how it ended. After the writer fails it goes on
// reading, so that the child is not blocked.
func (o *output) drain(to io.Writer) (ending outputEnd, failed error) {
	buffer := make([]byte, 32*1024)
	for {
		o.begin()
		n, err := o.from.Read(buffer)
		tooMuch, late := o.end(n)
		if n > 0 && failed == nil {
			if _, werr := to.Write(buffer[:n]); werr != nil {
				failed = errors.Wrap(werr, "writing a command's output")
			}
		}
		switch {
		case errors.Is(err, os.ErrDeadlineExceeded) && late:
			return outputEndCut, failed
		case errors.Is(err, os.ErrDeadlineExceeded):
			return outputEndHeld, failed
		case errors.Is(err, io.EOF), errors.Is(err, os.ErrClosed):
			return outputEndWhole, failed
		case err != nil:
			return outputEndWhole, errors.Wrap(err, "reading a command's output")
		case tooMuch:
			return outputEndHeld, failed
		}
	}
}

// feed writes the input to the child. A child that exits without reading all of
// it is not an error. An error from the reader is sent before the pipe is
// closed, so it is there when the child that saw the input end has exited.
func feed(to *os.File, from io.Reader, failed chan<- error) {
	defer func() { _ = to.Close() }()
	buffer := make([]byte, 32*1024)
	for {
		n, err := from.Read(buffer)
		if n > 0 {
			if _, werr := to.Write(buffer[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				failed <- errors.Wrap(err, "reading a command's input")
			}
			return
		}
	}
}

func (s *streams) copy() {
	for _, c := range s.copiers {
		go c()
	}
}

func (s *streams) closeChildEnds() {
	for _, f := range s.child {
		_ = f.Close()
	}
}

// abandon closes proc's ends when no copier has been started.
func (s *streams) abandon() {
	for _, f := range s.mine {
		_ = f.Close()
	}
}

// limit sets how long each output copier still waits for output.
func (s *streams) limit(budget time.Duration) {
	for _, o := range s.outputs {
		o.limit(budget)
	}
}

// lift removes the limit on each output copier's wait.
func (s *streams) lift() {
	for _, o := range s.outputs {
		o.mu.Lock()
		o.limited = false
		_ = o.from.SetReadDeadline(time.Time{})
		o.mu.Unlock()
	}
}

// cutAt sets the time at which each output copier gives up, for a run that is
// being stopped.
func (s *streams) cutAt(at time.Time) {
	for _, o := range s.outputs {
		o.mu.Lock()
		o.cutoff = at
		if o.limited {
			o.deadline()
		}
		o.mu.Unlock()
	}
}

// cut closes proc's ends and waits for the output copiers, so that no writer is
// called after Run returns. It does not wait for the input's copier, which can
// be blocked in the caller's reader.
func (s *streams) cut() {
	s.abandon()
	<-s.done
}

// err returns the first failure of the output or the input. It is called once,
// after cut.
func (s *streams) err() error {
	var first error
	for range len(s.outputs) {
		if err := <-s.read; first == nil {
			first = err
		}
	}
	select {
	case err := <-s.input:
		if first == nil {
			first = err
		}
	default:
	}
	return first
}
