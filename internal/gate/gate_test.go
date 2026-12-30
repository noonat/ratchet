package gate_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

// host starts real processes with the test's environment, and the extra
// variables.
func host(extra ...string) gate.Host {
	return gate.Host{Env: append(os.Environ(), extra...)}
}

// folders makes a folder for each name and returns their paths.
func folders(t *testing.T, names ...string) []string {
	t.Helper()
	root := t.TempDir()
	var paths []string
	for _, name := range names {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

// in returns a command that runs in the folder.
func in(folder, run string) gate.Command {
	return gate.Command{Run: run, Repo: "app", Dir: filepath.Base(folder), Folder: folder}
}

// run runs the commands on this machine. A command that hangs is stopped by its
// timeout, which fails the test on its outcome.
func run(t *testing.T, starter gate.Starter, commands ...gate.Command) []gate.Result {
	t.Helper()
	for i := range commands {
		if commands[i].Timeout == 0 {
			commands[i].Timeout = time.Minute
		}
	}
	results := gate.Run(t.Context(), gate.Gate{Commands: commands, Proofs: t.TempDir(), Starter: starter})
	if len(results) != len(commands) {
		t.Fatalf("%d results for %d commands", len(results), len(commands))
	}
	return results
}

func outcomes(results []gate.Result) []gate.Outcome {
	var all []gate.Outcome
	for _, r := range results {
		all = append(all, r.Outcome)
	}
	return all
}

func wantOutcomes(t *testing.T, results []gate.Result, want ...gate.Outcome) {
	t.Helper()
	if got := outcomes(results); !slices.Equal(got, want) {
		for _, r := range results {
			t.Logf("%+v", r)
		}
		t.Fatalf("outcomes %q, want %q", got, want)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// starterFunc adapts a test function to gate.Starter.
type starterFunc func(ctx context.Context, p gate.Process) (proc.Result, error)

func (f starterFunc) Run(ctx context.Context, p gate.Process) (proc.Result, error) {
	return f(ctx, p)
}

var exitedZero = proc.Result{End: proc.EndExited}

func TestACommandRunsInItsFolderWithTheGatesEnvironment(t *testing.T) {
	t.Parallel()

	dir := folders(t, "app")[0]
	other := t.TempDir()
	proofs := t.TempDir()
	// The outer values are those of a gate that runs another, and of a git hook.
	starter := host("RATCHET_PROOFS=/outer", "GIT_DIR="+other, "INHERITED=yes", "RATCHET_BY=agent", "PWD="+other)
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{in(dir, `pwd -P >cwd; echo "$RATCHET_PROOFS" >proofs; echo "${GIT_DIR-unset} $INHERITED $RATCHET_BY" >env; `+
			`cat >input; echo "$PWD" >pwd; ps -o pgid= -p $$ >group; echo $$ >pid`)},
		Proofs:  proofs,
		Starter: starter,
	})
	wantOutcomes(t, results, gate.OutcomePassed)

	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"cwd": real, "proofs": proofs, "env": "unset yes agent", "input": "",
		// sh replaces a PWD that names another folder.
		"pwd": real,
	} {
		if got := strings.TrimSuffix(read(t, filepath.Join(dir, file)), "\n"); got != want {
			t.Errorf("%s holds %q, want %q", file, got, want)
		}
	}
	// The command has a group of its own, which its shell does not lead.
	group, pid := strings.TrimSpace(read(t, filepath.Join(dir, "group"))), strings.TrimSpace(read(t, filepath.Join(dir, "pid")))
	if group == strconv.Itoa(syscall.Getpgrp()) || group == pid {
		t.Errorf("the shell %s is in the group %s", pid, group)
	}
}

func TestTheTimeoutOfACommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		command    time.Duration
		repository time.Duration
		want       time.Duration
	}{
		{
			name:       "the command's",
			command:    time.Second,
			repository: time.Hour,
			want:       time.Second,
		},
		{
			name:       "then the repository's",
			command:    0,
			repository: time.Hour,
			want:       time.Hour,
		},
		{
			name:       "then 20 minutes",
			command:    0,
			repository: 0,
			want:       20 * time.Minute,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got time.Duration
			starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
				got = p.Timeout
				return exitedZero, nil
			})
			c := in(t.TempDir(), "true")
			c.Timeout, c.RepoTimeout = tt.command, tt.repository
			gate.Run(t.Context(), gate.Gate{Commands: []gate.Command{c}, Starter: starter})
			if got != tt.want {
				t.Errorf("timeout %v, want %v", got, tt.want)
			}
		})
	}
}

func TestACommandThatRunsPastItsTimeoutIsTimedOut(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-2/2")

	c := in(t.TempDir(), "sleep 5")
	c.Timeout = time.Second
	results := run(t, host(), c)
	wantOutcomes(t, results, gate.OutcomeTimedOut)
	if r := results[0]; r.End != proc.EndTimedOut || r.Broken != "" {
		t.Errorf("result %+v", r)
	}
}

// sleepers returns the ids of the processes of this machine whose arguments are
// those of the sleep with that duration.
func sleepers(t *testing.T, duration string) []int {
	t.Helper()
	// The test's context has ended by the time a cleanup calls this.
	out, err := exec.CommandContext(context.WithoutCancel(t.Context()), "ps", "-A", "-o", "pid=,args=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []int
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[1] == "sleep" && fields[2] == duration {
			pid, err := strconv.Atoi(fields[0])
			if err != nil {
				t.Fatal(err)
			}
			found = append(found, pid)
		}
	}
	return found
}

func kill(t *testing.T, duration string) {
	t.Helper()
	for _, pid := range sleepers(t, duration) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// cancelAPipeline cancels a gate that runs a pipeline and returns how long the
// gate took to return after the cancel. It fails the test on anything else that
// is wrong, and on a gate that has not returned after 10 seconds, which is a
// hang and not a slow machine.
func cancelAPipeline(t *testing.T, duration string) time.Duration {
	t.Helper()
	// SIGKILL comes too late to help, so a stop that returns was ended by SIGTERM.
	starter := host()
	starter.KillAfterDuration = time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	t.Cleanup(func() { kill(t, duration) })
	done := make(chan []gate.Result, 1)
	c := in(t.TempDir(), "sleep "+duration+" | cat")
	go func() {
		done <- gate.Run(ctx, gate.Gate{Commands: []gate.Command{c}, Starter: starter})
	}()
	testutil.Wait(t, func() (string, bool) {
		return "no sleep yet", len(sleepers(t, duration)) == 1
	})

	canceled := time.Now()
	cancel()
	select {
	case results := <-done:
		took := time.Since(canceled)
		wantOutcomes(t, results, gate.OutcomeCanceled)
		if r := results[0]; r.Held || r.Left != nil || r.Err != nil {
			t.Fatalf("result %+v", r)
		}
		if left := sleepers(t, duration); left != nil {
			t.Fatalf("still running: %v", left)
		}
		return took
	case <-time.After(10 * time.Second):
		kill(t, duration)
		select {
		case <-done:
		case <-time.After(30 * time.Second):
		}
		t.Fatal("still running 10 seconds after the cancel")
		return 0
	}
}

// How long a stop takes depends on how long the machine takes to read /proc: up
// to 2.2 seconds was measured with the full suite running at a load of 40 to 60,
// and well under 1 second on a quiet machine. So the pipeline is canceled up to
// 5 times, and one of them has to return within 2 seconds. A stop that hangs
// fails the test at once.
func TestACancelStopsAPipeline(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-2/1")

	var late []time.Duration
	for try := range 5 {
		// The fraction tells this sleep from any other on the machine.
		took := cancelAPipeline(t, fmt.Sprintf("100.%d%d", os.Getpid(), try))
		if took <= 2*time.Second {
			return
		}
		late = append(late, took)
	}
	t.Errorf("every try returned more than 2 seconds after the cancel: %v", late)
}

func TestAGateThatChecksNothingIsBroken(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := folders(t, "app")[0]
	for name, content := range map[string]string{"data": "", "file": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	missing := in(filepath.Join(dir, "build"), "true")
	missing.Repo, missing.Dir = "web", "build"

	tests := []struct {
		name    string
		starter gate.Starter
		command gate.Command
		code    int
		started bool
		broken  []string
	}{
		{
			name:    "a program that is not there",
			starter: host(),
			command: in(dir, "not-a-program --flag"),
			code:    127,
			started: true,
			broken:  []string{"127", "find"},
		},
		{
			name:    "a file that cannot be executed",
			starter: host(),
			command: in(dir, "./data"),
			code:    126,
			started: true,
			broken:  []string{"126", "execute"},
		},
		// Without "--", sh reads this as its own option.
		{
			name:    "a command that starts with a dash",
			starter: host(),
			command: in(dir, "-n"),
			code:    127,
			started: true,
			broken:  []string{"127"},
		},
		{
			name:    "a command that says nothing",
			starter: host(),
			command: in(dir, "  "),
			code:    0,
			started: false,
			broken:  []string{"empty"},
		},
		{
			name:    "only comments",
			starter: host(),
			command: in(dir, "# one\n\n  # two \\\n"),
			code:    0,
			started: false,
			broken:  []string{"empty"},
		},
		{
			name:    "a line continuation alone",
			starter: host(),
			command: in(dir, "\\\n"),
			code:    0,
			started: false,
			broken:  []string{"empty"},
		},
		{
			name:    "no sh",
			starter: host("PATH="),
			command: in(dir, "true"),
			code:    0,
			started: false,
			broken:  []string{"sh is not on the PATH"},
		},
		{
			name:    "no environment",
			starter: gate.Host{},
			command: in(dir, "true"),
			code:    0,
			started: false,
			broken:  []string{"sh is not on the PATH"},
		},
		{
			name:    "a folder that is not there",
			starter: host(),
			command: missing,
			code:    0,
			started: false,
			broken:  []string{missing.Folder, `"web"`, "not there"},
		},
		{
			name:    "a file for a folder",
			starter: host(),
			command: in(filepath.Join(dir, "file"), "true"),
			code:    0,
			started: false,
			broken:  []string{"not a folder"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			results := run(t, tt.starter, tt.command)
			wantOutcomes(t, results, gate.OutcomeFailed)
			r := results[0]
			for _, part := range tt.broken {
				if !strings.Contains(r.Broken, part) {
					t.Errorf("broken %q does not say %q", r.Broken, part)
				}
			}
			if started := r.End != 0; started != tt.started || r.Code != tt.code || (!tt.started && r.Err == nil) {
				t.Errorf("result %+v", r)
			}
		})
	}
}

func TestTheShellsExit127IsNamed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-2/4")

	results := run(t, host(), in(t.TempDir(), "not-a-program --flag"))
	wantOutcomes(t, results, gate.OutcomeFailed)
	if r := results[0]; r.Code != 127 || !strings.Contains(r.Broken, "exit 127") {
		t.Errorf("result %+v", r)
	}
}

func TestAnOrdinaryFailureIsNotBroken(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	a := folders(t, "a", "b")
	results := run(t, host(), in(a[0], "exit 3"), in(a[1], "kill -KILL $$"))
	// The shell that leads the group gives 128 and the signal's number for the
	// shell of the command.
	wantOutcomes(t, results, gate.OutcomeFailed, gate.OutcomeFailed)
	if r := results[0]; r.End != proc.EndExited || r.Code != 3 || r.Broken != "" {
		t.Errorf("result %+v", r)
	}
	if r := results[1]; r.End != proc.EndExited || r.Code != 128+int(syscall.SIGKILL) || r.Broken != "" {
		t.Errorf("result %+v", r)
	}
}

// A make that runs Ratchet passes its flags on, and a gate's make must not take
// them.
func TestTheFlagsOfAnOuterMakeAreDropped(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	flags := []string{"MAKEFLAGS=i", "MFLAGS=-i"}
	tests := []struct {
		name  string
		level string
		want  string
	}{
		{
			name:  "under make",
			level: "MAKELEVEL=1",
			want:  "unset unset unset\n",
		},
		{
			name:  "the user's own",
			level: "",
			want:  "i -i unset\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			// make check runs these tests under make.
			env := testutil.MakeEnv(flags...)
			if tt.level != "" {
				env = append(env, tt.level)
			}
			dir := t.TempDir()
			results := run(t, gate.Host{Env: env}, in(dir, `echo "${MAKEFLAGS-unset} ${MFLAGS-unset} ${MAKELEVEL-unset}" >make`))
			wantOutcomes(t, results, gate.OutcomePassed)
			if got := read(t, filepath.Join(dir, "make")); got != tt.want {
				t.Errorf("the command saw %q, want %q", got, tt.want)
			}
		})
	}
}

// A Result of proc has a Code of 0 for every child that did not exit, so each
// is a way to report a pass that did not happen.
func TestOnlyAnExitOfZeroPasses(t *testing.T) {
	t.Parallel()

	failed := errors.New("the disk is full")
	tests := []struct {
		name   string
		result proc.Result
		err    error
		want   gate.Outcome
		held   bool
		cut    bool
	}{
		{
			name:   "not started, with no error",
			result: proc.Result{},
			want:   gate.OutcomeFailed,
		},
		{
			name: "not started",
			err:  failed,
			want: gate.OutcomeFailed,
		},
		{
			name:   "signaled",
			result: proc.Result{End: proc.EndSignaled, Signal: syscall.SIGTERM},
			want:   gate.OutcomeFailed,
		},
		{
			name:   "timed out",
			result: proc.Result{End: proc.EndTimedOut},
			want:   gate.OutcomeTimedOut,
		},
		{
			name:   "canceled",
			result: proc.Result{End: proc.EndCanceled},
			want:   gate.OutcomeCanceled,
		},
		{
			name:   "exit 1",
			result: proc.Result{End: proc.EndExited, Code: 1},
			want:   gate.OutcomeFailed,
		},
		{
			name:   "exit 0",
			result: exitedZero,
			want:   gate.OutcomePassed,
		},
		// The exit status stands when its output or its cleanup failed
		// (ENG-17).
		{
			name:   "output held",
			result: exitedZero,
			err:    errors.Join(proc.ErrOutputHeld),
			want:   gate.OutcomePassed,
			held:   true,
		},
		{
			name:   "output cut",
			result: exitedZero,
			err:    errors.Join(failed, proc.ErrOutputCut),
			want:   gate.OutcomePassed,
			cut:    true,
		},
		{
			name:   "cleanup failed",
			result: exitedZero,
			err:    failed,
			want:   gate.OutcomePassed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			starter := starterFunc(func(context.Context, gate.Process) (proc.Result, error) {
				r := tt.result
				r.Left, r.Holders = []int{12}, []string{"12 sleep"}
				return r, tt.err
			})
			results := run(t, starter, in(t.TempDir(), "true"))
			wantOutcomes(t, results, tt.want)
			r := results[0]
			if !errors.Is(r.Err, tt.err) || r.Held != tt.held || r.Cut != tt.cut ||
				!slices.Equal(r.Left, []int{12}) || !slices.Equal(r.Holders, []string{"12 sleep"}) {
				t.Errorf("result %+v", r)
			}
			if started := tt.result.End != 0; !started && r.Broken == "" {
				t.Errorf("a command that did not start is not broken: %+v", r)
			}
			if r.Started.IsZero() || r.Finished.Before(r.Started) {
				t.Errorf("started %v, finished %v", r.Started, r.Finished)
			}
		})
	}
}

func TestAFailureEndsItsDirectoryOnly(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-3/2")

	a := folders(t, "one", "two")
	one, two := a[0], a[1]
	// The other directory is still running when the failure happens, and for a
	// while after it.
	results := run(
		t,
		host(),
		in(one, "echo first >>ran"),
		in(two, "while [ ! -e ../one/failing ]; do sleep 0.01; done; sleep 1; echo end >ran"),
		in(one, "echo second >>ran; touch failing; exit 1"),
		in(one, "echo third >>ran"),
		in(two, "echo after >>ran"),
	)
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed, gate.OutcomeFailed, gate.OutcomeNotRun, gate.OutcomePassed)
	if got := read(t, filepath.Join(one, "ran")); got != "first\nsecond\n" {
		t.Errorf("one ran %q", got)
	}
	if got := read(t, filepath.Join(two, "ran")); got != "end\nafter\n" {
		t.Errorf("two ran %q", got)
	}
	for i, r := range results {
		if tried := i != 3; r.Started.IsZero() == tried || r.Command.Folder == "" {
			t.Errorf("command %d: %+v", i, r)
		}
	}
}

func TestDirectoriesRunSideBySide(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-3/1")

	a := folders(t, "one", "two")
	results := run(
		t,
		host(),
		in(a[0], "touch here; while [ ! -e ../two/here ]; do sleep 0.01; done"),
		in(a[1], "touch here; while [ ! -e ../one/here ]; do sleep 0.01; done"),
	)
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed)
}

func TestTwoPathsToOneDirectoryAreOneDirectory(t *testing.T) {
	t.Parallel()

	a := folders(t, "app")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(a[0], link); err != nil {
		t.Fatal(err)
	}
	other := in(link, "touch ran")
	other.Repo = "web"
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		if p.Command == "false" {
			return proc.Result{End: proc.EndExited, Code: 1}, nil
		}
		return exitedZero, nil
	})
	missing := filepath.Join(a[0], "build")
	tests := []struct {
		name   string
		first  gate.Command
		second gate.Command
		want   []gate.Outcome
	}{
		{
			name:   "through a link",
			first:  in(a[0], "false"),
			second: other,
			want:   []gate.Outcome{gate.OutcomeFailed, gate.OutcomeNotRun},
		},
		{
			name:   "a folder that is not there",
			first:  in(missing, "true"),
			second: in(missing+string(filepath.Separator), "true"),
			want:   []gate.Outcome{gate.OutcomeFailed, gate.OutcomeNotRun},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wantOutcomes(t, run(t, starter, tt.first, tt.second), tt.want...)
		})
	}
}

// The first of two commands that run side by side starts a process of its own,
// and what stops it leaves the second alone.
func TestACommandThatExitsLeavesTheOneBesideIt(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-17/6")

	a := folders(t, "one", "two")
	exited := make(chan struct{})
	starter := starterFunc(func(ctx context.Context, p gate.Process) (proc.Result, error) {
		result, err := host().Run(ctx, p)
		if p.Dir == a[0] {
			close(exited)
		}
		return result, err
	})
	go func() {
		<-exited
		_ = os.WriteFile(filepath.Join(a[1], "go"), nil, 0o600)
	}()
	results := run(
		t,
		starter,
		in(a[0], "while [ ! -e ../two/up ]; do sleep 0.01; done; sleep 30 >/dev/null 2>&1 &"),
		in(a[1], "touch up; while [ ! -e go ]; do sleep 0.01; done; touch end"),
	)
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed)
	if !exists(filepath.Join(a[1], "end")) {
		t.Error("the second command did not reach its end")
	}
}

func TestACancelEndsEveryDirectory(t *testing.T) {
	t.Parallel()

	a := folders(t, "one", "two")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var mu sync.Mutex
	var started []string
	waiting := make(chan struct{})
	starter := starterFunc(func(ctx context.Context, p gate.Process) (proc.Result, error) {
		mu.Lock()
		started = append(started, p.Command)
		mu.Unlock()
		if p.Command != "wait" {
			return exitedZero, nil
		}
		waiting <- struct{}{}
		<-ctx.Done()
		return proc.Result{End: proc.EndCanceled}, nil
	})
	go func() {
		<-waiting
		<-waiting
		cancel()
	}()
	results := gate.Run(ctx, gate.Gate{
		Commands: []gate.Command{
			in(a[0], "first"), in(a[0], "wait"), in(a[1], "wait"), in(a[0], "later"), in(a[1], "later"),
		},
		Starter: starter,
	})
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomeCanceled, gate.OutcomeCanceled, gate.OutcomeCanceled, gate.OutcomeCanceled)
	slices.Sort(started)
	if !slices.Equal(started, []string{"first", "wait", "wait"}) {
		t.Errorf("started %q", started)
	}
	if !results[3].Started.IsZero() || results[3].Broken != "" {
		t.Errorf("a command that was not tried: %+v", results[3])
	}
}

// A command that failed before the cancel has ended its directory, so what
// follows it did not run for that reason.
func TestACancelAfterAFailureLeavesTheRestNotRun(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	starter := starterFunc(func(context.Context, gate.Process) (proc.Result, error) {
		cancel()
		return proc.Result{End: proc.EndExited, Code: 1}, nil
	})
	results := gate.Run(ctx, gate.Gate{Commands: []gate.Command{in(dir, "false"), in(dir, "true")}, Starter: starter})
	wantOutcomes(t, results, gate.OutcomeFailed, gate.OutcomeNotRun)
}

// A panic on a goroutine ends the process, and would leave the commands of the
// other directories running.
func TestAPanicStopsTheOtherDirectoriesFirst(t *testing.T) {
	t.Parallel()

	a := folders(t, "one", "two")
	waiting := make(chan struct{})
	stopped := false
	starter := starterFunc(func(ctx context.Context, p gate.Process) (proc.Result, error) {
		if p.Command == "panic" {
			<-waiting
			panic("the starter broke")
		}
		close(waiting)
		<-ctx.Done()
		stopped = true
		return proc.Result{End: proc.EndCanceled}, nil
	})
	// A panic that cancels nothing leaves Run waiting for the other directory.
	returned := make(chan any, 1)
	go func() {
		defer func() { returned <- recover() }()
		gate.Run(t.Context(), gate.Gate{Commands: []gate.Command{in(a[0], "panic"), in(a[1], "wait")}, Starter: starter})
	}()
	var recovered any
	testutil.WaitWithin(t, 10*time.Second, func() (string, bool) {
		select {
		case recovered = <-returned:
			return "", true
		default:
			return "Run has not returned", false
		}
	})
	if !stopped {
		t.Error("the other directory had not returned")
	}
	// The stack of the goroutine that panicked is part of it.
	if message := fmt.Sprint(recovered); !strings.Contains(message, "the starter broke") || !strings.Contains(message, "gate_test.go") {
		t.Errorf("recovered %q", message)
	}
}

// A container's start can fail because the context ended, and a canceled command
// is neither a pass nor a failure (STA-2).
func TestAStartThatFailsAfterACancelIsCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	starter := starterFunc(func(context.Context, gate.Process) (proc.Result, error) {
		cancel()
		return proc.Result{}, errors.New("the start was interrupted")
	})
	results := gate.Run(ctx, gate.Gate{Commands: []gate.Command{in(t.TempDir(), "true")}, Starter: starter})
	wantOutcomes(t, results, gate.OutcomeCanceled)
	if results[0].Broken != "" {
		t.Errorf("result %+v", results[0])
	}
}

// proc refuses a negative wait, which shows that it gets the Host's without a
// test that waits for one.
func TestTheHostsWaitReachesProc(t *testing.T) {
	t.Parallel()

	starter := host()
	starter.KillAfterDuration = -time.Second
	results := run(t, starter, in(t.TempDir(), "true"))
	wantOutcomes(t, results, gate.OutcomeFailed)
	if !strings.Contains(results[0].Broken, "negative duration") {
		t.Errorf("result %+v", results[0])
	}
}

// A command can exit by itself just as the gate is canceled. Its result stands,
// and no other command is started.
func TestNoCommandStartsAfterACancel(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var started []string
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		started = append(started, p.Command)
		cancel()
		return exitedZero, nil
	})
	results := gate.Run(ctx, gate.Gate{Commands: []gate.Command{in(dir, "first"), in(dir, "second")}, Starter: starter})
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomeCanceled)
	if !slices.Equal(started, []string{"first"}) {
		t.Errorf("started %q", started)
	}
}

// Each of these has something that the shell runs.
func TestACommandWithACommentStillRuns(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, command := range []string{"true", "# why\nexit 1", "\\\nexit 1", "# a comment ends at its line \\\nexit 1", "echo a \\\n# b", ":"} {
		results := run(t, host(), in(t.TempDir(), command))
		want := gate.OutcomePassed
		if strings.Contains(command, "exit 1") {
			want = gate.OutcomeFailed
		}
		if r := results[0]; r.Outcome != want || r.Broken != "" {
			t.Errorf("%q: %+v", command, r)
		}
	}
}

// The shell that leads the group keeps what a command sees and returns.
func TestTheSecondShellChangesNothingThatACommandSees(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	sh, err := proc.LookPath("sh", os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	results := run(t, host(), in(dir, `echo "$0 $# $1" >args`))
	wantOutcomes(t, results, gate.OutcomePassed)
	if got := read(t, filepath.Join(dir, "args")); got != sh+" 0 \n" {
		t.Errorf("the command saw %q", got)
	}
	for command, code := range map[string]int{
		"exit 126": 126, "exit 127": 127, "trap 'exit 4' EXIT": 4, "trap 'exit 5' TERM; kill -TERM $$": 5,
	} {
		if r := run(t, host(), in(dir, command))[0]; r.End != proc.EndExited || r.Code != code {
			t.Errorf("%q: %+v", command, r)
		}
	}
}

// Two paths to a folder that is not there yet lead to one directory.
func TestAMissingFolderThroughALinkIsOneDirectory(t *testing.T) {
	t.Parallel()

	a := folders(t, "a")[0]
	link := filepath.Join(filepath.Dir(a), "l")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	starter := starterFunc(func(context.Context, gate.Process) (proc.Result, error) { return exitedZero, nil })
	results := run(t, starter, in(filepath.Join(a, "b", "c"), "true"), in(filepath.Join(link, "b", "c"), "true"))
	wantOutcomes(t, results, gate.OutcomeFailed, gate.OutcomeNotRun)
}
