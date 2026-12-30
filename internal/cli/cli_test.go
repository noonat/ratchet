package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
)

// refused is what a usage mistake prints as text.
func refused(message string) string {
	return "ratchet: " + message + "\nfix: ratchet --help\n"
}

// builtVersion is the version in this test binary's build information. There is
// none unless the tests run with -buildvcs=true.
func builtVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{
			name:   "version",
			args:   []string{"--version"},
			stdout: "ratchet " + builtVersion() + "\n",
		},
		{
			name:   "help",
			args:   []string{"--help"},
			stdout: help(""),
		},
		{
			name:   "no arguments",
			code:   2,
			stderr: refused("no command was given"),
		},
		{
			name:   "unknown command",
			args:   []string{"lst"},
			code:   2,
			stderr: refused(`unknown command "lst"`),
		},
		{
			name:   "unknown flag",
			args:   []string{"--bogus"},
			code:   2,
			stderr: refused(`unknown flag "--bogus"`),
		},
		{
			name:   "extra argument",
			args:   []string{"--version", "x"},
			code:   2,
			stderr: refused(`unexpected argument "x" with --version`),
		},
		{
			name:   "unknown command with --json",
			args:   []string{"lst", "--json"},
			code:   2,
			stdout: `{"error":{"code":"usage","message":"unknown command \"lst\"","fix":["ratchet --help"]}}` + "\n",
		},
		{
			name:   "--json alone",
			args:   []string{"--json"},
			code:   2,
			stdout: `{"error":{"code":"usage","message":"no command was given","fix":["ratchet --help"]}}` + "\n",
		},
		{
			name:   "--json with --help",
			args:   []string{"--json", "--help"},
			code:   2,
			stdout: `{"error":{"code":"usage","message":"unexpected argument \"--json\" with --help","fix":["ratchet --help"]}}` + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			code := Run(Process{Args: tt.args, Stdout: &stdout, Stderr: &stderr})
			if code != tt.code || stdout.String() != tt.stdout || stderr.String() != tt.stderr {
				t.Errorf("Run(%q) = %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q",
					tt.args, code, stdout.String(), stderr.String(), tt.code, tt.stdout, tt.stderr)
			}
		})
	}
}

// fullDisk fails every write, as /dev/full does.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

func TestRunFailsWhenTheOutputCannotBeWritten(t *testing.T) {
	t.Parallel()

	var stderr strings.Builder
	code := Run(Process{Args: []string{"--version"}, Stdout: fullDisk{}, Stderr: &stderr})
	want := "ratchet: writing the output: no space left on device\n"
	if code != 1 || stderr.String() != want {
		t.Errorf("Run = %d, stderr %q, want 1 and %q", code, stderr.String(), want)
	}

	// The stack starts where the error entered Ratchet.
	stderr.Reset()
	Run(Process{Args: []string{"--version"}, Stdout: fullDisk{}, Stderr: &stderr, Env: []string{"RATCHET_DEBUG=1"}})
	if got := topFrame(t, stderr.String()); got != "github.com/noonat/ratchet/internal/cli.write" {
		t.Errorf("the stack starts at %s, want cli.write:\n%s", got, stderr.String())
	}
}

// closedPipe fails every write, as a pipe with no reader does.
type closedPipe struct{}

func (closedPipe) Write([]byte) (int, error) { return 0, syscall.EPIPE }

func TestAViewThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a.md": front("1") + "# A\n\n" + steps(" ")})
	for _, args := range [][]string{{"list"}, {"list", "--json"}, {"log", "a"}, {"list", "a"}, {"nope", "--json"}} {
		var stderr strings.Builder
		args := append(args, "--dir", ".")
		if code := Run(Process{Args: args, Stdout: closedPipe{}, Stderr: &stderr, Dir: root}); code == 0 || stderr.Len() > 0 {
			t.Errorf("%q: a closed pipe gave %d and %q", args, code, stderr.String())
		}
		if code := Run(Process{Args: args, Stdout: fullDisk{}, Stderr: &stderr, Dir: root}); code == 0 ||
			!strings.Contains(stderr.String(), "no space left on device") {
			t.Errorf("%q: a full disk gave %d and %q", args, code, stderr.String())
		}
	}
}

func TestARefusalThatCannotBeWrittenKeepsItsCode(t *testing.T) {
	t.Parallel()

	var stderr strings.Builder
	code := Run(Process{Args: []string{"--json"}, Stdout: fullDisk{}, Stderr: &stderr})
	want := "ratchet: writing the output: no space left on device\n"
	if code != 2 || stderr.String() != want {
		t.Errorf("Run = %d, stderr %q, want 2 and %q", code, stderr.String(), want)
	}
}

// topFrame returns the function of the first frame of the stack in the output.
func topFrame(t *testing.T, printed string) string {
	t.Helper()
	_, after, found := strings.Cut(printed, "-- stack trace:\n  | ")
	if !found {
		t.Fatalf("no stack in:\n%s", printed)
	}
	frame, _, _ := strings.Cut(after, "\n")
	return frame
}

// readPlan stands for a function of Ratchet's that reads a file.
func readPlan(path string) error {
	_, err := os.ReadFile(path)
	return errors.Wrap(err, "reading the plan")
}

func TestTheStackIsShownOnlyWithDebug(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-6/1")

	path := filepath.Join(t.TempDir(), "missing")
	err := errors.WithMessage(readPlan(path), "listing")
	message := "listing: reading the plan: open " + path + ": no such file or directory"

	printed := func(env ...string) string {
		var stdout, stderr strings.Builder
		p := Process{Stdout: &stdout, Stderr: &stderr, Env: env}
		if code := finish(p, optionsOf(p), nil, err); code != 1 || stdout.String() != "" {
			t.Errorf("finish = %d, stdout %q", code, stdout.String())
		}
		return stderr.String()
	}

	for _, env := range [][]string{nil, {"RATCHET_DEBUG="}, {"RATCHET_DEBUG=0"}, {"RATCHET_DEBUG=1", "RATCHET_DEBUG=0"}} {
		if got, want := printed(env...), "ratchet: "+message+"\n"; got != want {
			t.Errorf("with %q printed %q, want %q", env, got, want)
		}
	}
	debugged := printed("HOME=/nowhere", "RATCHET_DEBUG=1")
	if !strings.HasPrefix(debugged, "ratchet: "+message+"\n") {
		t.Errorf("the message does not come first:\n%s", debugged)
	}
	if strings.HasPrefix(debugged, "ratchet: "+message+"\n"+message) {
		t.Errorf("the message is printed twice:\n%s", debugged)
	}
	if got := topFrame(t, debugged); got != "github.com/noonat/ratchet/internal/cli.readPlan" {
		t.Errorf("the stack starts at %s, want cli.readPlan:\n%s", got, debugged)
	}
}

func TestFinish(t *testing.T) {
	t.Parallel()

	zero := 0
	full := &api.Refusal{
		Code:    "open-todos",
		Message: "the step has open todos",
		Fix:     []string{"ratchet start s-1", "ratchet done s-1 -m <reason>"},
		Items: []api.Item{{
			ID:    "t-1",
			Title: "first",
			Path:  "plan.md",
			Count: &zero,
		}, {
			Title: "second",
		}},
		Path:   "plans/a.md",
		Line:   12,
		Change: "{\n  \"logs\": \"x\"\n}\n",
	}
	fullText := "ratchet: plans/a.md:12: the step has open todos\n" +
		"  t-1  first  plan.md  (0)\n" +
		"  second\n" +
		"change to commit:\n  {\n    \"logs\": \"x\"\n  }\n" +
		"fix: ratchet start s-1\n" +
		"fix: ratchet done s-1 -m <reason>\n"
	warnings := []error{errors.New("left /tmp/a behind"), errors.New("left /tmp/b behind")}
	warned := "warning: left /tmp/a behind\nwarning: left /tmp/b behind\n"

	tests := []struct {
		name     string
		json     bool
		warnings []error
		err      error
		code     int
		stdout   string
		stderr   string
	}{
		{
			name: "nothing",
		},
		{
			name:     "warnings",
			warnings: warnings,
			stderr:   warned,
		},
		{
			name:     "warnings with --json",
			json:     true,
			warnings: warnings,
			stderr:   warned,
		},
		{
			name:   "a refusal as text",
			err:    full,
			code:   1,
			stderr: fullText,
		},
		{
			name:   "a wrapped refusal",
			err:    errors.WithMessage(full, "closing"),
			code:   1,
			stderr: fullText,
		},
		{
			name:   "a refusal with a path and no line",
			err:    &api.Refusal{Code: "no-such-path", Message: "m", Path: "p"},
			code:   1,
			stderr: "ratchet: p: m\n",
		},
		{
			name:     "a refusal as JSON, after warnings",
			json:     true,
			warnings: warnings,
			err:      full,
			code:     1,
			stderr:   warned,
			stdout: `{"error":{"code":"open-todos","message":"the step has open todos",` +
				`"fix":["ratchet start s-1","ratchet done s-1 -m <reason>"],` +
				`"items":[{"id":"t-1","title":"first","path":"plan.md","count":0},{"title":"second"}],` +
				`"path":"plans/a.md","line":12,"change":"{\n  \"logs\": \"x\"\n}\n"}}` + "\n",
		},
		{
			name:   "an error that is no refusal, with --json",
			json:   true,
			err:    errors.New("broke"),
			code:   1,
			stderr: "ratchet: broke\n",
		},
		{
			name:     "an error after warnings",
			warnings: warnings,
			err:      errors.New("broke"),
			code:     1,
			stderr:   warned + "ratchet: broke\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			code := finish(Process{Stdout: &stdout, Stderr: &stderr}, options{json: tt.json}, tt.warnings, tt.err)
			if code != tt.code || stdout.String() != tt.stdout || stderr.String() != tt.stderr {
				t.Errorf("finish = %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q",
					code, stdout.String(), stderr.String(), tt.code, tt.stdout, tt.stderr)
			}
		})
	}
}

func TestDebugPrintsEachMessageOnce(t *testing.T) {
	t.Parallel()

	gitFailed := fmt.Errorf("fatal: not a repo\nhint: run it elsewhere")
	numbered := fmt.Errorf("two choices:\n(1) stop")
	marked := &fs.PathError{Op: "open", Path: "‹draft›", Err: fs.ErrNotExist}
	tests := []struct {
		name    string
		err     error
		message string
		// detail says that %+v has more than the message, and stack that the
		// more includes a stack.
		detail bool
		stack  bool
	}{
		{
			name:    "a cause of two lines",
			err:     errors.Wrap(gitFailed, "git status"),
			message: "git status: fatal: not a repo\nhint: run it elsewhere",
			detail:  true,
			stack:   true,
		},
		{
			name:    "a line that starts with (1)",
			err:     errors.Wrap(numbered, "asking"),
			message: "asking: two choices:\n(1) stop",
			detail:  true,
			stack:   true,
		},
		{
			name:    "text that %+v would change",
			err:     errors.Wrap(marked, "reading"),
			message: "reading: open ‹draft›: file does not exist",
			detail:  true,
			stack:   true,
		},
		{
			name:    "context and no stack",
			err:     errors.WithMessage(numbered, "asking"),
			message: "asking: two choices:\n(1) stop",
			detail:  true,
		},
		{
			name:    "no stack",
			err:     gitFailed,
			message: "fatal: not a repo\nhint: run it elsewhere",
		},
		{
			name:    "no stack and a line that starts with (1)",
			err:     numbered,
			message: "two choices:\n(1) stop",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr strings.Builder
			finish(Process{Stderr: &stderr}, options{debug: true}, nil, tt.err)
			printed := stderr.String()

			start := "ratchet: " + tt.message + "\n"
			if !tt.detail {
				if printed != start {
					t.Errorf("printed %q, want %q", printed, start)
				}
				return
			}
			if !strings.HasPrefix(printed, start+"(1) ") || strings.Count(printed, tt.message) != 1 {
				t.Errorf("want the message once and then the detail:\n%s", printed)
			}
			if got := strings.Contains(printed, "-- stack trace:"); got != tt.stack {
				t.Errorf("a stack was printed: %v, want %v:\n%s", got, tt.stack, printed)
			}
		})
	}
}

func TestDebugAddsNoStackToARefusal(t *testing.T) {
	t.Parallel()

	var stdout, stderr strings.Builder
	p := Process{Args: []string{"lst"}, Stdout: &stdout, Stderr: &stderr, Env: []string{"RATCHET_DEBUG=1"}}
	if code := Run(p); code != 2 || stderr.String() != refused(`unknown command "lst"`) {
		t.Errorf("Run = %d, stderr %q", code, stderr.String())
	}

	stderr.Reset()
	finish(p, options{debug: true}, []error{errors.New("left behind")}, nil)
	if !strings.Contains(stderr.String(), "-- stack trace:") {
		t.Errorf("a warning with debug has no stack:\n%s", stderr.String())
	}
}

func TestVersionOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{
			name: "no build information",
			want: "(devel)",
		},
		{
			name: "empty version",
			info: &debug.BuildInfo{},
			ok:   true,
			want: "(devel)",
		},
		{
			name: "version",
			info: &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}},
			ok:   true,
			want: "v1.2.3",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := versionOf(tt.info, tt.ok); got != tt.want {
				t.Errorf("versionOf = %q, want %q", got, tt.want)
			}
		})
	}
}
