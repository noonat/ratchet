// Package proc starts every child process that Ratchet starts, and stops each
// the same way (ENG-17). A caller passes in everything a child gets: the
// program's absolute path, the folder, the environment and the standard
// streams. proc reads nothing of its own process for them.
package proc

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

const (
	// defaultKillAfterDuration is how long a process has to exit after SIGTERM before it
	// gets SIGKILL (ENG-17).
	defaultKillAfterDuration time.Duration = 5 * time.Second
	// killWaitDuration is how long proc waits for processes to be gone after SIGKILL
	// before it reports them as still running.
	killWaitDuration time.Duration = time.Second
	// killLimitDuration ends a stop that goes on finding processes it has not sent
	// SIGKILL, as with one that forks without end. It counts from the first
	// SIGKILL.
	killLimitDuration time.Duration = 3 * killWaitDuration
)

// Cmd is a child process to start.
type Cmd struct {
	// Path is the program's absolute path. LookPath finds a program on a PATH.
	Path string
	// Args are the arguments following the program name.
	Args []string
	// Dir is the absolute path of the folder the child starts in.
	Dir string
	// Env is the environment that the child inherits, which the caller passes
	// in. It is never nil. The variables that git uses to choose a repository are
	// removed from it before the child starts.
	Env []string
	// Set adds Ratchet's variables after the inherited environment is filtered.
	Set []string
	// Stdin is what the child reads. When nil, the child reads /dev/null. A
	// reader that is not an *os.File is read by a goroutine that Run does not
	// wait for, so it can still be read after Run returns.
	Stdin io.Reader
	// Stdout receives the child's standard output. Nil discards it. Run waits
	// for each Write to return, even after a timeout or cancellation.
	Stdout io.Writer
	// Stderr receives the child's standard error. Nil discards it. If it
	// shares a writer with Stdout, their Write calls are serialized.
	Stderr io.Writer
	// TimeoutDuration stops the child after that long. Zero sets no timeout.
	TimeoutDuration time.Duration
	// KillAfterDuration is how long the child has to exit after SIGTERM. Zero means 5
	// seconds.
	KillAfterDuration time.Duration
	// Mark is set for a child that can start other processes. On Linux its
	// descendants that kept their environment are then stopped when the child
	// exits or is stopped, in whatever process group they are. Without Mark only
	// a timeout or a cancel reaches them, through the child's group.
	Mark bool
	// Track marks a child without stopping its descendants, so that Result.Holders
	// can name those that still hold its output.
	Track bool
}

// End says how a child ended. The zero value means it did not start.
type End int

const (
	// EndExited is a child that exited by itself, with Result.Code.
	EndExited End = iota + 1
	// EndSignaled is a child that a signal ended, Result.Signal, which proc did not
	// send for a timeout or a cancel.
	EndSignaled
	// EndTimedOut is a child that proc stopped because its TimeoutDuration passed.
	EndTimedOut
	// EndCanceled is a child that proc stopped, or did not start, because the
	// context ended.
	EndCanceled
)

// Result is how a child ran.
type Result struct {
	// End records how the child ended.
	End End
	// Code is the exit status when End is EndExited.
	Code int
	// Signal is the terminating signal when End is EndSignaled.
	Signal syscall.Signal
	// Left holds the ids of processes that were still running after SIGKILL. A
	// group that could not be checked process by process is given as its id,
	// negated, and a child that was not seen to exit is given by its id. The
	// caller reports them.
	Left []int
	// Stopped holds the ids of the processes with the child's mark that were
	// signaled because they were still running after it had exited by itself.
	Stopped []int
	// Holders names the processes with the child's mark that were running when
	// ErrOutputHeld was returned, each as its id and program name. It is empty
	// for a child without a mark, and on a platform without /proc.
	Holders []string
}

// ErrOutputHeld is returned when a process that outlived the child still held
// its output open KillAfterDuration later. The output can be incomplete. The Result
// still says how the child ended.
var ErrOutputHeld = errors.New("a process left behind by the command held its output open")

// ErrOutputCut is returned when reading a command's output ended at the limit of
// a stop, because the caller's Write took the time. Some of the output can be
// lost. Whether a process still held it open is not known.
var ErrOutputCut = errors.New("reading the command's output ended at the limit after the stop")

// Run starts the child and waits for it. A nonzero exit, a signal, a timeout
// and a cancel are not errors: the Result says which happened. An error means
// that the child did not start, when Result.End is zero, or that its input,
// output or cleanup failed.
//
// No writer is called after Run returns. So a Write that never returns keeps Run
// from returning, also after a timeout or a cancel has stopped the child.
func Run(ctx context.Context, c Cmd) (Result, error) {
	if err := c.check(); err != nil {
		return Result{}, err
	}
	if ctx.Err() != nil {
		return Result{End: EndCanceled}, nil
	}
	return run(ctx, c)
}

// check refuses what os/exec would fill in from Ratchet's own process: a nil
// Env is inherited, a bare name is searched on PATH, and an empty or relative
// folder is read from the working directory.
func (c Cmd) check() error {
	switch {
	case c.Env == nil:
		return errors.New("a command needs an environment, and Env is nil")
	case !filepath.IsAbs(c.Path):
		return errors.New("a command needs the program's absolute path, not \"" + c.Path + "\"")
	case !filepath.IsAbs(c.Dir):
		return errors.New("a command needs an absolute folder, not \"" + c.Dir + "\"")
	case c.TimeoutDuration < 0 || c.KillAfterDuration < 0:
		return errors.New("a command cannot have a negative duration")
	}
	return nil
}

func (c Cmd) killAfterDuration() time.Duration {
	if c.KillAfterDuration == 0 {
		return defaultKillAfterDuration
	}
	return c.KillAfterDuration
}

// command returns the exec.Cmd without its streams.
func (c Cmd) command(mark string) *exec.Cmd {
	// env is never nil, which os/exec would take as Ratchet's own environment.
	env := append(withoutGitRepository(c.Env), c.Set...)
	if mark != "" {
		env = append(env, mark)
	}
	return &exec.Cmd{Path: c.Path, Args: slices.Concat([]string{c.Path}, c.Args), Dir: c.Dir, Env: env}
}

// stdinFile returns the file the child can read directly. It returns nil and
// true for a nil Stdin, which os/exec reads from /dev/null.
func (c Cmd) stdinFile() (*os.File, bool) {
	if c.Stdin == nil {
		return nil, true
	}
	f, ok := c.Stdin.(*os.File)
	return f, ok
}
