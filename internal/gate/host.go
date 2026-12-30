package gate

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
)

// Host starts commands as processes of this machine.
type Host struct {
	// Env is the environment that the commands inherit, without the variables
	// that git uses to choose a repository (ENG-17). sh is looked up on its
	// PATH.
	Env []string
	// KillAfterDuration is how long a stopped command has to exit after SIGTERM. Zero
	// means 5 seconds.
	KillAfterDuration time.Duration
}

// leaderScript keeps a shell of Ratchet's as the leader of the command's process
// group. A shell replaces itself with the last program of its command, and a
// setsid that leads a group forks and exits 0 while its program runs on, so
// "setsid false" passed. The exit after it keeps this shell from doing the same.
//
// A command can signal its own group, as "kill 0" does, and under sh alone its
// traps then decide what happens. So the leader catches the signals that end a
// shell and that a command is likely to send, or it would end though the command
// handled them. A signal that is caught, unlike one that is ignored, is at its
// default in the second shell.
const leaderScript = `trap : HUP INT QUIT TERM USR1 USR2 PIPE ALRM; "$0" -c -- "$1"; exit $?`

// Run starts the command with sh and waits for it.
func (h Host) Run(ctx context.Context, p Process) (proc.Result, error) {
	sh, err := proc.LookPath("sh", h.Env)
	if err != nil {
		return proc.Result{}, errors.Wrap(err, "finding the shell of a gate command")
	}
	return proc.Run(ctx, proc.Cmd{
		// After "--", sh does not read a command that starts with a dash as one
		// of its own options. "sh -c -n" would run nothing. The first sh has the
		// command run by a second one, whose $0 is sh's path as it would be
		// alone.
		Path: sh, Args: []string{"-c", "--", leaderScript, sh, p.Command},
		Dir: p.Dir, Env: withoutOuterMake(h.Env), Set: p.Set,
		Stdout: p.Stdout, Stderr: p.Stderr,
		TimeoutDuration: p.Timeout, KillAfterDuration: h.KillAfterDuration,
		// A command can start processes in sessions of their own.
		Mark: true,
	})
}

// makeVariables are what make passes to the commands of its recipes.
var makeVariables = []string{"MAKEFLAGS", "MFLAGS", "MAKELEVEL"}

// withoutOuterMake drops those variables when Ratchet itself runs under make,
// which MAKELEVEL says. A gate that runs make would otherwise take the outer
// make's flags, and with -i from there it exits 0 though a check failed. A
// MAKEFLAGS that the user sets outside make is kept.
func withoutOuterMake(env []string) []string {
	underMake := slices.ContainsFunc(env, func(v string) bool {
		return strings.HasPrefix(v, "MAKELEVEL=")
	})
	if !underMake {
		return env
	}
	kept := []string{}
	for _, v := range env {
		if name, _, _ := strings.Cut(v, "="); !slices.Contains(makeVariables, name) {
			kept = append(kept, v)
		}
	}
	return kept
}
