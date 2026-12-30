// Package gate runs the commands of a step's gate. It reads no plan: a caller
// resolves the commands first, and can start them with something other than a
// process on this machine.
package gate

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
)

const (
	// defaultTimeout applies to a command when neither it nor its repository
	// gives one (GATE-2).
	defaultTimeout = 20 * time.Minute
	// proofsVariable holds the folder of the plan's proof files (GATE-12).
	proofsVariable = "RATCHET_PROOFS"
	// These are the exit codes of a shell that could not run a program
	// (GATE-2).
	exitNotExecutable = 126
	exitNotFound      = 127
	// A shell gives this and the signal's number for a command that a signal
	// ended.
	exitSignaled = 128
)

// Command is one command of a gate, ready to be run.
type Command struct {
	// Run is the command text passed to the shell.
	Run string
	// Repo is the repository named by the plan and recorded in the gate row.
	Repo string
	// Dir is the path within Repo as recorded in the gate row.
	Dir string
	// Folder is the absolute path of the directory the command runs in. It may
	// not be there.
	Folder string
	// Timeout is the command's timeout, or zero when omitted.
	Timeout time.Duration
	// RepoTimeout is the repository's default timeout, or zero when omitted.
	RepoTimeout time.Duration
	// Reused is the time of the recorded pass that stands in for a run of the
	// command (GATE-7), and zero for a command that Run runs.
	Reused time.Time
}

// Process is what a Starter is asked to run.
type Process struct {
	// Command is the shell command. Its shell must not lead the process group
	// (GATE-2).
	Command string
	// Dir is the working directory of the shell.
	Dir string
	// Set holds Ratchet's own variables, which are added to the environment
	// the command inherits.
	Set []string
	// Stdout receives standard output until Starter.Run returns.
	Stdout io.Writer
	// Stderr receives standard error until Starter.Run returns.
	Stderr io.Writer
	// Timeout is the maximum time allowed for the command.
	Timeout time.Duration
}

// Starter runs a command and waits for it. The result and the error are those
// of proc.Run.
type Starter interface {
	// Run starts the process and waits for its result.
	Run(ctx context.Context, p Process) (proc.Result, error)
}

// Gate is what Run runs. Run invokes Output and Done serially from a delivery
// goroutine, so commands do not wait for either callback. After a cancel or
// timeout it waits at most PatienceDuration for a callback to return. That call can
// still be running after Run returns, and no other call follows it.
type Gate struct {
	// Commands lists the commands in the order used for results.
	Commands []Command
	// Proofs is the absolute path of the folder of the plan's proof files.
	Proofs string
	// Starter runs each command that needs to execute.
	Starter Starter

	// Output receives each delivered line as it arrives, when set.
	Output func(Line)
	// Done receives each completed command's result and index, when set.
	// LogError and Undelivered are available in the result returned by Run.
	// That result also omits Log when the log disappeared during the gate.
	Done func(int, Result)
	// BacklogBytes is the number of queued output bytes before lines are dropped.
	// Each line counts its text plus 128 bytes. Zero uses 8 MiB.
	BacklogBytes int
	// PatienceDuration is the callback wait after cancellation or timeout. Zero uses 2 seconds.
	PatienceDuration time.Duration
	// Log is nil when the workspace keeps no logs.
	Log *Log
	// slot is set only when this gate acquired one of the machine's slots.
	slot int
}

// Outcome is what became of a command. The values are those of a gate run in
// JSON (AGC-13). The zero value describes no outcome and is not a pass.
type Outcome string

const (
	// OutcomePassed means the command exited successfully.
	OutcomePassed Outcome = "passed"
	// OutcomeFailed means the command failed or could not start.
	OutcomeFailed Outcome = "failed"
	// OutcomeTimedOut means the command was stopped at its deadline.
	OutcomeTimedOut Outcome = "timed-out"
	// OutcomeCanceled means the command was canceled.
	OutcomeCanceled Outcome = "canceled"
	// OutcomeNotRun is a command after one that did not pass in its directory.
	OutcomeNotRun Outcome = "not-run"
	// OutcomeReused is a command that did not run, because a recorded pass of it
	// still holds.
	OutcomeReused Outcome = "reused"
)

// Result is how one command of a gate went.
type Result struct {
	// Command is the command whose outcome is reported.
	Command Command
	// Outcome is the result of running, skipping, or reusing the command.
	Outcome Outcome
	// End says how the command ended and is zero when it did not start.
	End proc.End
	// Code is the exit code when End is proc.EndExited.
	Code int
	// Signal is the terminating signal when End is proc.EndSignaled.
	Signal syscall.Signal
	// Broken says why the command checked nothing: it could not start, or the
	// shell could not find or execute a program (GATE-2). It is empty for a
	// command that did.
	Broken string
	// Started is when the command was attempted, or zero when it was not tried.
	Started time.Time
	// Finished is when the attempt ended, or zero when it was not tried.
	Finished time.Time
	// Err is why the command did not start, or what went wrong with its output
	// or its cleanup. It does not change the Outcome of a command that ran.
	Err error
	// Left holds the process IDs still running after SIGKILL, as proc.Result does.
	Left []int
	// Holders names the processes that held output open.
	Holders []string
	// Held reports that a remaining process held output open. Output may be incomplete.
	Held bool
	// Cut reports that the stop's time limit cut off output.
	Cut bool
	// Stopped holds the processes that the command left running when it exited,
	// and that were stopped. A command can start work that it does not wait for,
	// as with "&", and exit 0 before the work has said anything.
	Stopped []int
	// Tail is the last lines of the output of a command that failed or timed
	// out, which go back to the worker (GATE-4).
	Tail string
	// Log is the path of the gate log when the workspace keeps one.
	Log string
	// LogError explains why the gate log is incomplete, when present.
	LogError string
	// Undelivered counts the lines of the command that Output did not get. The
	// log has them when LogError is empty, up to its cap for one command.
	Undelivered int
}

// Run runs the gate and returns one result for each command, in the order of
// g.Commands. The commands of one directory run one after another, and a command
// that does not pass ends its directory only. The directories run side by side
// (GATE-3).
//
// Every command has ended or been stopped when Run returns. What it started is
// stopped as ENG-17 says, and a process that could not be stopped is in its
// command's result. A process that cleared its environment escapes that, and so
// does one outside the command's process group on a platform where it cannot be
// found by its mark, such as macOS.
func Run(ctx context.Context, g Gate) []Result {
	results, _ := runGate(ctx, g, nil)
	return results
}

// RunWithSlots runs a gate under the machine-wide limit (GATE-10).
// An error means no command ran, because a slot could not be taken.
func RunWithSlots(ctx context.Context, g Gate, q SlotScope) ([]Result, error) {
	return runGate(ctx, g, &q)
}

func runGate(ctx context.Context, g Gate, q *SlotScope) ([]Result, error) {
	results := make([]Result, len(g.Commands))
	for i, c := range g.Commands {
		results[i].Command = c
	}

	// A panic on a goroutine ends the process, and would leave the commands of
	// the other directories running. So each goroutine recovers, the others are
	// canceled, and Run panics once they have returned.
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	var panicked atomic.Pointer[string]

	var record recorder
	if g.Output != nil || g.Done != nil {
		record.delivery = newDelivery(g, cancel)
	}
	runs := slices.ContainsFunc(g.Commands, Command.runs)
	var s slot
	if q != nil {
		var err error
		s, err = takeSlot(running, *q, record, runs)
		if err != nil {
			if d := record.delivery; d != nil {
				d.finish(running, true)
				if message := d.failure(); message != "" {
					panic(message)
				}
			}
			return nil, err
		}
		g.slot = s.number
		defer s.release()
	}
	// A gate that reuses a pass for each command is no gate run, and writes no
	// log (GATE-16).
	if g.Log != nil && runs {
		started := time.Now()
		var warnings []string
		prune(g.Log.Folder, g.Log.Days, started, func(w string) { warnings = append(warnings, w) })
		record.log = openLog(*g.Log, g.Commands, started)
		// A panic while commands run leaves the log without a last line, which
		// reads as interrupted. A function of the caller that panics after the
		// last command has ended can find the last line written.
		defer record.log.close(nil)
		for _, w := range warnings {
			record.narrate("%s", w)
		}
	}

	var directories sync.WaitGroup
	for _, members := range byDirectory(g.Commands) {
		directories.Go(func() {
			defer func() {
				if v := recover(); v != nil {
					message := fmt.Sprintf("running a gate's commands: %v\n\n%s", v, debug.Stack())
					panicked.CompareAndSwap(nil, &message)
					cancel()
				}
			}()
			g.runDirectory(running, record, members, results)
		})
	}
	directories.Wait()
	s.release()

	if message := panicked.Load(); message != nil {
		if record.delivery != nil {
			record.delivery.finish(running, true)
		}
		panic(*message)
	}
	// The delivery records a panic before it cancels the commands, so a gate
	// that the panic stopped is seen here.
	if record.log != nil && (record.delivery == nil || record.delivery.failure() == "") {
		record.closeLog(results)
	}
	if d := record.delivery; d != nil {
		timedOut := slices.ContainsFunc(results, func(r Result) bool { return r.Outcome == OutcomeTimedOut })
		for i, n := range d.finish(ctx, timedOut) {
			results[i].Undelivered = n
		}
		if message := d.failure(); message != "" {
			panic(message)
		}
	}
	return results, nil
}

// closeLog writes the log's last line and gives each result the log's path, and
// why the log is incomplete when it is.
func (r recorder) closeLog(results []Result) {
	// A log that has failed takes no last line.
	r.log.close(&logFooter{Gates: Runs(results)})
	failure := r.log.failure()
	for i := range results {
		if !results[i].Command.runs() {
			continue
		}
		results[i].Log = r.log.path
		if failure != nil {
			results[i].LogError = failure.Error()
		}
	}
	// What follows is said to the caller only, since the log is closed.
	if r.delivery == nil {
		return
	}
	switch {
	case failure != nil:
		r.delivery.line(Line{Stream: StreamRatchet, Text: clean([]byte("the gate log is incomplete: " + failure.Error()))})
	// Only now is it known that the log neither failed nor cut lines.
	case !r.log.cut && r.delivery.leftAny():
		r.delivery.line(Line{Stream: StreamRatchet, Text: "the log has the lines that were not delivered"})
	}
}

// byDirectory groups the indexes of the commands by the directory they run in.
// Two paths that lead to one directory, as through a link or a second mount of
// it, are one group, so that its commands do not run at once.
func byDirectory(commands []Command) [][]int {
	type directory struct {
		path string
		info os.FileInfo
	}
	var seen []directory
	var groups [][]int
	for i, c := range commands {
		d := directory{path: resolved(filepath.Clean(c.Folder))}
		// A folder that is not there is compared by its path.
		d.info, _ = os.Stat(c.Folder)
		n := slices.IndexFunc(seen, func(other directory) bool {
			return d.path == other.path || d.info != nil && other.info != nil && os.SameFile(d.info, other.info)
		})
		if n < 0 {
			n = len(seen)
			seen, groups = append(seen, d), append(groups, nil)
		}
		groups[n] = append(groups[n], i)
	}
	return groups
}

// resolved returns the path with the links of the part of it that is there
// resolved.
func resolved(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolved(parent), filepath.Base(path))
}

// runDirectory runs the commands of one directory and records each in results.
// It writes only the entries of its own commands.
func (g Gate) runDirectory(ctx context.Context, record recorder, members []int, results []Result) {
	rest := Outcome("")
	for _, i := range members {
		// A reused pass was decided before any command started, so what happens
		// to the others does not change it.
		if !results[i].Command.runs() {
			results[i].Outcome = OutcomeReused
			record.report(i, results[i])
			continue
		}
		if rest == "" && ctx.Err() != nil {
			rest = OutcomeCanceled
		}
		if rest != "" {
			results[i].Outcome, results[i].Log = rest, record.logPath()
			record.report(i, results[i])
			continue
		}
		results[i] = g.run(ctx, record, i)
		results[i].Log = record.logPath()
		record.report(i, results[i])
		switch results[i].Outcome {
		case OutcomePassed:
		case OutcomeCanceled:
			rest = OutcomeCanceled
		default:
			rest = OutcomeNotRun
		}
	}
}

// run runs the command at that index of the gate.
func (g Gate) run(ctx context.Context, record recorder, index int) Result {
	c := g.Commands[index]
	r := Result{Command: c, Started: time.Now()}
	output := record.output(index + 1)
	result, err := g.start(ctx, c, output)
	// The Starter calls the writers no more, so what is left of a line is its
	// end.
	output.out.flush()
	output.err.flush()
	r.Finished = time.Now()
	r.End, r.Code, r.Signal = result.End, result.Code, result.Signal
	r.Left, r.Holders = result.Left, result.Holders
	r.Held, r.Cut = errors.Is(err, proc.ErrOutputHeld), errors.Is(err, proc.ErrOutputCut)
	r.Err = err

	// Code is 0 for a command that did not exit, so only End says that it did.
	switch {
	case r.End == proc.EndExited && r.Code == 0:
		r.Outcome = OutcomePassed
	case r.End == proc.EndTimedOut:
		r.Outcome = OutcomeTimedOut
	case r.End == proc.EndCanceled || r.End == 0 && ctx.Err() != nil:
		r.Outcome = OutcomeCanceled
	default:
		r.Outcome = OutcomeFailed
		r.Broken = broken(r)
	}
	r.Stopped = result.Stopped
	switch r.Outcome {
	case OutcomePassed:
	case OutcomeFailed, OutcomeTimedOut:
		r.Tail = output.tail.String()
	case OutcomeCanceled, OutcomeNotRun, OutcomeReused:
	}
	record.ended(index+1, r)
	return r
}

// runs reports whether Run runs the command, as it does unless a recorded pass
// stands in for it.
func (c Command) runs() bool { return c.Reused.IsZero() }

// timeout is how long the command may run (GATE-2).
func (c Command) timeout() time.Duration {
	return cmp.Or(c.Timeout, c.RepoTimeout, defaultTimeout)
}

// doesNothing reports a command that holds only blank lines, comments and line
// continuations, for which the shell exits 0.
func doesNothing(command string) bool {
	for line := range strings.Lines(command) {
		// A comment ends at its line's end, also after a backslash.
		switch rest := strings.TrimSpace(line); {
		case rest == "", strings.HasPrefix(rest, "#"):
		case strings.TrimLeft(line, " \t") == "\\\n":
		default:
			return false
		}
	}
	return true
}

// broken says why a failed command checked nothing, and is empty for one that
// did.
func broken(r Result) string {
	switch {
	case r.End == 0 && r.Err != nil:
		return r.Err.Error()
	case r.End == 0:
		return "the command did not start"
	case r.End == proc.EndExited && r.Code == exitNotExecutable:
		return "exit 126: the shell cannot execute a program that the command runs"
	case r.End == proc.EndExited && r.Code == exitNotFound:
		return "exit 127: the shell cannot find a program that the command runs"
	}
	return ""
}

// start refuses a command that would check nothing or cannot start, and gives
// the Starter the others.
func (g Gate) start(ctx context.Context, c Command, output *commandOutput) (proc.Result, error) {
	if doesNothing(c.Run) {
		return proc.Result{}, errors.New("the command is empty but for comments, so it would check nothing")
	}
	// This is looked at just before the command starts, because a command of
	// another directory can have made the folder, and any before it can have
	// removed it. Without it, the error of a missing folder would name sh
	// (DIS-6).
	info, err := os.Stat(c.Folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return proc.Result{}, errors.New(fmt.Sprintf("the folder %s, which a command of repository %q runs in, is not there", c.Folder, c.Repo))
	case err != nil:
		return proc.Result{}, errors.Wrapf(err, "reading the folder of a command of repository %q", c.Repo)
	case !info.IsDir():
		return proc.Result{}, errors.New(fmt.Sprintf("%s, which a command of repository %q runs in, is not a folder", c.Folder, c.Repo))
	}
	set := []string{proofsVariable + "=" + g.Proofs}
	if g.slot != 0 {
		set = append(set, slotVariable+"="+strconv.Itoa(g.slot))
	}
	return g.Starter.Run(ctx, Process{
		Command: c.Run,
		Dir:     c.Folder,
		Set:     set,
		Stdout:  &output.out,
		Stderr:  &output.err,
		Timeout: c.timeout(),
	})
}
