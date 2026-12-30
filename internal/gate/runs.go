package gate

import (
	"strconv"
	"syscall"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/proc"
)

// signalNames are the names of the signals that end commands, as JSON gives
// them (AGC-13).
var signalNames = map[syscall.Signal]string{
	syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT", syscall.SIGQUIT: "SIGQUIT",
	syscall.SIGILL: "SIGILL", syscall.SIGTRAP: "SIGTRAP", syscall.SIGABRT: "SIGABRT",
	syscall.SIGBUS: "SIGBUS", syscall.SIGFPE: "SIGFPE", syscall.SIGKILL: "SIGKILL",
	syscall.SIGSEGV: "SIGSEGV", syscall.SIGPIPE: "SIGPIPE", syscall.SIGALRM: "SIGALRM",
	syscall.SIGTERM: "SIGTERM", syscall.SIGXCPU: "SIGXCPU", syscall.SIGXFSZ: "SIGXFSZ",
	syscall.SIGUSR1: "SIGUSR1", syscall.SIGUSR2: "SIGUSR2", syscall.SIGSYS: "SIGSYS",
}

func signalName(s syscall.Signal) string {
	if name := signalNames[s]; name != "" {
		return name
	}
	return "signal " + strconv.Itoa(int(s))
}

// Runs returns the results as the gate runs of JSON output and of a gate log.
func Runs(results []Result) []api.GateRun {
	runs := make([]api.GateRun, 0, len(results))
	for _, r := range results {
		run := api.GateRun{
			Command: r.Command.Run, Repo: r.Command.Repo, Dir: r.Command.Dir,
			Outcome: api.Outcome(r.Outcome), Log: r.Log, LogError: r.LogError,
		}
		switch {
		case r.Outcome == OutcomeReused:
			run.At = stamp(r.Command.Reused)
		case !r.Started.IsZero():
			run.At, run.Seconds = stamp(r.Started), r.Finished.Sub(r.Started).Seconds()
		}
		switch r.End {
		case proc.EndExited:
			run.Exit = &r.Code
		case proc.EndSignaled:
			run.Signal = signalName(r.Signal)
		case proc.EndTimedOut, proc.EndCanceled:
		default:
			// The command did not start.
			if r.Err != nil {
				run.Error = r.Err.Error()
			}
		}
		runs = append(runs, run)
	}
	return runs
}

func stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}
