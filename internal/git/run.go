package git

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
)

// overrides are settings that would change an answer, set for every command but
// a commit so that the user's configuration does not. A stale file system
// monitor or untracked cache hides changes. A split index would add files to the
// repository for a temporary index, and safecrlf makes adding a file fail. The
// monitor is set to nothing, because git without a built-in one takes "false" for
// the program to run. With
// ignoreStat, or with ctime or parts of the stat data left out, an edit can go
// unseen. Writing an index runs the post-index-change hook, and making a work
// tree runs others, so these commands run no hooks.
var overrides = []string{
	"core.fsmonitor=",
	"core.untrackedCache=false",
	"core.splitIndex=false",
	"core.safecrlf=false",
	"core.ignoreStat=false",
	"core.trustctime=true",
	"core.checkStat=default",
	"core.hooksPath=" + os.DevNull,
}

// commitOverrides are the settings of a commit, whose hooks are the user's
// rules and run. The reflog entry is how the commit is found again.
var commitOverrides = []string{
	"core.fsmonitor=",
	"core.untrackedCache=false",
	"core.logAllRefUpdates=true",
}

// command is one git command.
type command struct {
	dir   string
	args  []string
	stdin []byte
	// index is the index file the command uses in place of the repository's.
	index string
	// writes says that the command changes the repository or an index, so it may
	// take the locks that a reader leaves to others.
	writes bool
	// commit says that the command is a commit, which runs the user's hooks and
	// keeps the user's language.
	commit bool
	// literal takes each path argument as it is written, without pathspec magic.
	literal bool
	// set holds more variables, and config more settings.
	set    []string
	config []string
	// timeout replaces that of a read. An operation whose context has a deadline
	// of its own gives it here too.
	timeout time.Duration
}

// output is what a git command printed and how it ran.
type output struct {
	stdout []byte
	stderr []byte
	result proc.Result
}

// CommandError is a git command that did not exit 0. Its message holds git's
// standard error.
type CommandError struct {
	// Args is the argument list passed to Git, excluding the executable.
	Args []string
	// Result records how the process ended.
	Result proc.Result
	// Stdout is the output Git wrote to standard output.
	Stdout string
	// Stderr is the output Git wrote to standard error.
	Stderr string
}

func (e *CommandError) Error() string {
	message := "git " + strings.Join(e.Args, " ")
	switch e.Result.End {
	case proc.EndExited:
		message += " exited " + strconv.Itoa(e.Result.Code)
	case proc.EndSignaled:
		message += " was ended by " + e.Result.Signal.String()
	case proc.EndTimedOut:
		message += " timed out"
	case proc.EndCanceled:
		message += " was canceled"
	}
	for _, text := range []string{e.Stderr, e.Stdout} {
		if text = strings.TrimSpace(text); text != "" {
			message += ": " + text
		}
	}
	return message
}

// errTimedOut is the cause of a context that ends an operation of several
// commands at its timeout.
var errTimedOut = errors.New("the git operation timed out")

// run runs a git command. It returns an error when git did not exit 0, and also
// when something kept its output open, because the output can then be
// incomplete.
func (g *CLI) run(ctx context.Context, c command) (output, error) {
	out, err := g.start(ctx, c)
	exited := out.result.End == proc.EndExited && out.result.Code == 0
	if err == nil && exited {
		return out, nil
	}
	doing := "running git in " + c.dir
	failed := &CommandError{Args: c.args, Result: out.result, Stderr: string(out.stderr)}
	// The output of a commit is shown to the user, and that of the others is
	// data.
	if c.commit {
		failed.Stdout = string(out.stdout)
	}
	switch {
	case out.result.End == 0, exited:
		// git did not start, or it succeeded and proc did not.
		return out, errors.WithMessage(err, doing+": git "+strings.Join(c.args, " "))
	case out.result.End == proc.EndCanceled && errors.Is(context.Cause(ctx), errTimedOut):
		failed.Result.End = proc.EndTimedOut
	case out.result.End == proc.EndCanceled:
		return out, errors.Wrap(ctx.Err(), doing+": "+failed.Error())
	}
	return out, errors.Wrap(failed, doing)
}

// start runs a git command, and returns its output and how it ran. The error is
// that of proc.Run: a git that exits with another code than 0 has none.
func (g *CLI) start(ctx context.Context, c command) (output, error) {
	set := []string{
		// Git fails where it would ask for a password, and an empty askpass
		// program is not replaced by the user's.
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		// The user's pathspec variables would change what a path means.
		"GIT_LITERAL_PATHSPECS=0",
		"GIT_GLOB_PATHSPECS=0",
		"GIT_NOGLOB_PATHSPECS=0",
		"GIT_ICASE_PATHSPECS=0",
	}
	if c.literal {
		set = append(set, "GIT_LITERAL_PATHSPECS=1")
	}
	settings := commitOverrides
	if !c.commit {
		settings = overrides
		// The messages that are looked for in stderr are not translated.
		set = append(set, "LC_ALL=C")
	}
	var args []string
	for _, s := range slices.Concat(settings, c.config) {
		args = append(args, "-c", s)
	}
	if !c.writes {
		set = append(set, "GIT_OPTIONAL_LOCKS=0")
	}
	if c.index != "" {
		set = append(set, "GIT_INDEX_FILE="+c.index)
	}
	var stdout, stderr bytes.Buffer
	cmd := proc.Cmd{
		Path: g.program, Args: append(args, c.args...), Dir: c.dir,
		Env: g.environ, Set: append(set, c.set...),
		Stdout: &stdout, Stderr: &stderr,
		TimeoutDuration: c.timeout, KillAfterDuration: g.killAfter,
		// A hook can leave a process behind, which a warning names.
		Track: c.commit,
	}
	if cmd.TimeoutDuration == 0 {
		cmd.TimeoutDuration = g.readTimeout
	}
	if c.stdin != nil {
		cmd.Stdin = bytes.NewReader(slices.Clone(c.stdin))
	}
	result, err := proc.Run(ctx, cmd)
	return output{stdout: stdout.Bytes(), stderr: stderr.Bytes(), result: result}, err
}

// line returns the output of a command that prints one value, without the
// newline git adds. A path can itself end in a newline.
func (g *CLI) line(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := g.run(ctx, command{dir: dir, args: args})
	return strings.TrimSuffix(string(out.stdout), "\n"), err
}

// records splits output whose records each end in a zero byte.
func records(out []byte) []string {
	s := strings.TrimSuffix(string(out), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

// zeroed is the input for a command that reads paths that each end in a zero
// byte.
func zeroed(paths []string) []byte {
	var b bytes.Buffer
	for _, p := range paths {
		b.WriteString(p)
		b.WriteByte(0)
	}
	return b.Bytes()
}
