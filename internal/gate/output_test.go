package gate_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

// lines runs the commands and returns their results and every line.
func lines(t *testing.T, starter gate.Starter, commands ...gate.Command) ([]gate.Result, []gate.Line) {
	t.Helper()
	var got []gate.Line
	for i := range commands {
		if commands[i].Timeout == 0 {
			commands[i].Timeout = time.Minute
		}
	}
	results := gate.Run(t.Context(), gate.Gate{
		Commands: commands, Starter: starter,
		Output: func(l gate.Line) { got = append(got, l) },
	})
	return results, got
}

// texts returns the text of each line of the stream.
func texts(all []gate.Line, stream gate.Stream) []string {
	var found []string
	for _, l := range all {
		if l.Stream == stream {
			found = append(found, l.Text)
		}
	}
	return found
}

// writes is a Starter that writes each part to standard output in one call, and
// then ends as the result says.
func writes(result proc.Result, parts ...string) starterFunc {
	return func(_ context.Context, p gate.Process) (proc.Result, error) {
		for _, part := range parts {
			if _, err := p.Stdout.Write([]byte(part)); err != nil {
				return proc.Result{}, err
			}
		}
		return result, nil
	}
}

var exitedOne = proc.Result{End: proc.EndExited, Code: 1}

func TestALineIsDeliveredBeforeItsCommandExits(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-4/1")

	dir := t.TempDir()
	// The command goes on only once its first line has arrived.
	c := in(dir, "echo one; while [ ! -e go ]; do sleep 0.01; done; echo two")
	c.Timeout = 30 * time.Second
	var got []string
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{c},
		Starter:  host(),
		Output: func(l gate.Line) {
			got = append(got, l.Text)
			if l.Text == "one" {
				_ = os.WriteFile(filepath.Join(dir, "go"), nil, 0o600)
			}
		},
	})
	wantOutcomes(t, results, gate.OutcomePassed)
	if !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("lines %q", got)
	}
}

func TestALastLineWithoutANewlineIsDelivered(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-4/2")

	a := folders(t, "a", "b")
	results, got := lines(t, host(), in(a[0], "printf 'out\\nlast'"), in(a[1], "printf 'err' >&2"))
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed)
	for _, want := range []gate.Line{
		{
			Command: 1,
			Stream:  gate.StreamOut,
			Text:    "out",
		},
		{
			Command: 1,
			Stream:  gate.StreamOut,
			Text:    "last",
		},
		{
			Command: 2,
			Stream:  gate.StreamErr,
			Text:    "err",
		},
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no line %+v in %+v", want, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("lines %+v", got)
	}
}

func TestALongLineIsSplit(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-4/3")

	results, got := lines(t, host(), in(t.TempDir(), "head -c 1048576 /dev/zero | tr '\\0' a; echo; echo end"))
	wantOutcomes(t, results, gate.OutcomePassed)
	all := texts(got, gate.StreamOut)
	if len(all) != 5 || all[4] != "end" || strings.Join(all[:4], "") != strings.Repeat("a", 1024*1024) {
		t.Errorf("%d lines", len(all))
	}
	for _, line := range all {
		if len(line) > 256*1024 {
			t.Errorf("a line of %d bytes", len(line))
		}
	}
}

// A carriage return ends a line too, and the limit does not fall inside a
// character.
func TestWhereALineEnds(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", 256*1024-1)
	tests := []struct {
		name  string
		parts []string
		want  []string
	}{
		{
			name:  "line feeds and empty lines",
			parts: []string{"a\n\nb\n"},
			want:  []string{"a", "", "b"},
		},
		{
			name:  "progress",
			parts: []string{"10%\r20%\rdone\n"},
			want:  []string{"10%", "20%", "done"},
		},
		{
			name:  "CRLF",
			parts: []string{"a\r\nb\r\n"},
			want:  []string{"a", "b"},
		},
		{
			name:  "CRLF in two writes",
			parts: []string{"a\r", "\nb"},
			want:  []string{"a", "b"},
		},
		{
			name:  "a line in several writes",
			parts: []string{"a", "b", "c\nd"},
			want:  []string{"abc", "d"},
		},
		{
			name:  "just the limit",
			parts: []string{long + "a\nb"},
			want:  []string{long + "a", "b"},
		},
		{
			name:  "a character across the limit",
			parts: []string{long + "é\n"},
			want:  []string{long, "é"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, got := lines(t, writes(exitedZero, tt.parts...), in(t.TempDir(), "true"))
			if all := texts(got, gate.StreamOut); !slices.Equal(all, tt.want) {
				t.Errorf("%d lines %.80q", len(all), all)
			}
		})
	}
}

// A command's output is not trusted in a terminal (AGC-12).
func TestOutputCannotControlATerminal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		output string
		want   string
		tail   string
	}{
		{
			name:   "a tab",
			output: "a\tb",
			want:   "a\tb",
			tail:   "a\tb",
		},
		{
			name:   "NUL and BEL",
			output: "a\x00b\a",
			want:   `a\x00b\x07`,
			tail:   `a\x00b\x07`,
		},
		{
			name:   "a byte that is not UTF-8",
			output: "a\xffb",
			want:   `a\xffb`,
			tail:   `a\xffb`,
		},
		{
			name:   "a cursor movement",
			output: "\x1b[2J\x1b]0;t\a",
			want:   `\x1b[2J\x1b]0;t\x07`,
			tail:   `\x1b[2J\x1b]0;t\x07`,
		},
		{
			name:   "an escape alone",
			output: "a\x1b",
			want:   `a\x1b`,
			tail:   `a\x1b`,
		},
		{
			name:   "a one-character CSI, an override and a separator",
			output: "\u009b\u202e\u2028",
			want:   `\u009b\u202e\u2028`,
			tail:   `\u009b\u202e\u2028`,
		},
		{
			name:   "colors",
			output: "\x1b[1;31mred\x1b[0m.",
			want:   "\x1b[1;31mred\x1b[0m.\x1b[0m",
			tail:   "red.",
		},
		{
			name:   "a color that is not reset",
			output: "\x1b[32mok",
			want:   "\x1b[32mok\x1b[0m",
			tail:   "ok",
		},
		{
			name:   "a color that is reset",
			output: "\x1b[32mok\x1b[0m",
			want:   "\x1b[32mok\x1b[0m",
			tail:   "ok",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			results, got := lines(t, writes(exitedOne, tt.output), in(t.TempDir(), "false"))
			if all := texts(got, gate.StreamOut); !slices.Equal(all, []string{tt.want}) {
				t.Errorf("lines %q, want %q", all, tt.want)
			}
			if results[0].Tail != tt.tail+"\n" {
				t.Errorf("tail %q, want %q", results[0].Tail, tt.tail)
			}
		})
	}
}

func TestTheTailOfAFailure(t *testing.T) {
	t.Parallel()

	numbered := func(n, width int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%0*d\n", width, i)
		}
		return b.String()
	}
	long := strings.Repeat("x", 1024*1024) + "end"
	tests := []struct {
		name   string
		output string
		lines  int
		first  string
		start  string
	}{
		{
			name:   "200 lines at the most",
			output: numbered(1000, 4),
			lines:  201,
			first:  "[800 earlier lines cut]",
			start:  "0800",
		},
		{
			name:   "16 KiB at the most",
			output: numbered(100, 1023),
			lines:  17,
			first:  "[84 earlier lines cut]",
			start:  fmt.Sprintf("%01023d", 84),
		},
		{
			name:   "one line cut",
			output: numbered(17, 1023),
			lines:  17,
			first:  "[1 earlier line cut]",
			start:  fmt.Sprintf("%01023d", 1),
		},
		{
			name:   "a long last line",
			output: "a\n" + long,
			lines:  3,
			first:  "[1 earlier line cut]",
			start:  "[the start of a long line cut]",
		},
		{
			name:   "all of a short output",
			output: "a\nb\n",
			lines:  2,
			first:  "a",
			start:  "b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			results, _ := lines(t, writes(exitedOne, tt.output), in(t.TempDir(), "false"))
			got := strings.Split(strings.TrimSuffix(results[0].Tail, "\n"), "\n")
			if len(got) != tt.lines || got[0] != tt.first || got[1] != tt.start {
				t.Errorf("%d lines, starting %.60q", len(got), got[:min(2, len(got))])
			}
		})
	}
}

// A line longer than the tail keeps its end, also when it was split for
// delivery, and no character is cut in two.
func TestTheEndOfALongLineIsKept(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		output string
		want   string
	}{
		// The split leaves a last piece of 3 bytes.
		"split": {
			output: strings.Repeat("x", 512*1024) + "end",
			want:   strings.Repeat("x", 16*1024-3) + "end",
		},
		"characters": {
			output: strings.Repeat("é", 16*1024) + "a",
			want:   strings.Repeat("é", 8*1024-1) + "a",
		},
	} {
		results, _ := lines(t, writes(exitedOne, tt.output), in(t.TempDir(), "false"))
		if got := results[0].Tail; got != "[the start of a long line cut]\n"+tt.want+"\n" {
			t.Errorf("%s: %d bytes, %.80q", name, len(got), got)
		}
	}
}

func TestWhichResultsHaveATail(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		result proc.Result
		want   string
	}{
		{
			result: exitedZero,
			want:   "",
		},
		{
			result: exitedOne,
			want:   "a\n",
		},
		{
			result: proc.Result{End: proc.EndTimedOut},
			want:   "a\n",
		},
		{
			result: proc.Result{End: proc.EndCanceled},
			want:   "",
		},
	} {
		results, _ := lines(t, writes(tt.result, "a\n"), in(t.TempDir(), "true"))
		if results[0].Tail != tt.want {
			t.Errorf("%+v: tail %q", tt.result, results[0].Tail)
		}
	}
}

func TestWhatRatchetSaysOfACommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		result proc.Result
		err    error
		want   string
	}{
		{
			name:   "broken",
			result: proc.Result{End: proc.EndExited, Code: 127},
			err:    nil,
			want:   "command 1 is a broken gate: exit 127",
		},
		{
			name:   "timed out",
			result: proc.Result{End: proc.EndTimedOut},
			err:    nil,
			want:   "command 1 timed out after 1m0s",
		},
		{
			name:   "canceled",
			result: proc.Result{End: proc.EndCanceled},
			err:    nil,
			want:   "command 1 was canceled",
		},
		{
			name:   "a signal's code",
			result: proc.Result{End: proc.EndExited, Code: 137},
			err:    nil,
			want:   "command 1 exited 137, which a shell gives for a command that SIGKILL ended",
		},
		{
			name:   "left",
			result: proc.Result{End: proc.EndExited, Left: []int{4, 5}},
			err:    nil,
			want:   "command 1 left processes running after SIGKILL: 4 5",
		},
		{
			name:   "held",
			result: proc.Result{End: proc.EndExited, Holders: []string{"4 (sleep)"}},
			err:    proc.ErrOutputHeld,
			want:   "holding its output open, so some of it can be missing: 4 (sleep)",
		},
		{
			name:   "cut",
			result: exitedZero,
			err:    proc.ErrOutputCut,
			want:   "some output of command 1 was lost",
		},
		{
			name:   "cleanup",
			result: exitedZero,
			err:    os.ErrPermission,
			want:   "command 1: permission denied",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			starter := starterFunc(func(context.Context, gate.Process) (proc.Result, error) { return tt.result, tt.err })
			_, got := lines(t, starter, in(t.TempDir(), "true"))
			said := texts(got, gate.StreamRatchet)
			if len(said) != 1 || !strings.Contains(said[0], tt.want) || got[0].Command != 0 {
				t.Errorf("said %q", said)
			}
		})
	}
	// Nothing is said of a plain pass or failure.
	for _, result := range []proc.Result{exitedZero, exitedOne, {
		End:  proc.EndExited,
		Code: 128,
	}} {
		if _, got := lines(t, writes(result), in(t.TempDir(), "true")); len(got) != 0 {
			t.Errorf("%+v: lines %+v", result, got)
		}
	}
}

func TestResultsAreReportedAsCommandsEnd(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	a := folders(t, "a", "b")
	slow := in(a[0], "echo slow; while [ ! -e go ]; do sleep 0.01; done")
	slow.Timeout = 30 * time.Second
	var events []string
	// Calls are never two at once.
	var calling atomic.Int32
	enter := func() {
		if calling.Add(1) != 1 {
			t.Error("two calls at once")
		}
		time.Sleep(time.Millisecond)
		calling.Add(-1)
	}
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{slow, in(a[1], "echo fast; exit 1"), in(a[1], "true")},
		Starter:  host(),
		Output:   func(l gate.Line) { enter(); events = append(events, "line "+l.Text) },
		Done: func(i int, r gate.Result) {
			enter()
			events = append(events, fmt.Sprintf("done %d %s", i, r.Outcome))
			if i == 2 {
				_ = os.WriteFile(filepath.Join(a[0], "go"), nil, 0o600)
			}
		},
	})
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomeFailed, gate.OutcomeNotRun)
	at := func(event string) int { return slices.Index(events, event) }
	if len(events) != 5 || at("line fast") > at("done 1 failed") || at("done 1 failed") > at("done 2 not-run") ||
		at("done 2 not-run") > at("done 0 passed") || at("line slow") > at("done 0 passed") {
		t.Errorf("events %q", events)
	}
}

// stalled is a reader of a pipe that nobody reads.
func stalled(t *testing.T) func(gate.Line) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// Closing the reading end ends the write that is still blocked.
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return func(l gate.Line) {
		_, _ = w.WriteString(l.Text + "\n")
	}
}

// flood writes far more than a pipe holds, and then records that it has.
const flood = "head -c 1000000 /dev/zero | tr '\\0' a | fold -w 100; echo; touch written"

func written(t *testing.T, dirs ...string) {
	t.Helper()
	testutil.Wait(t, func() (string, bool) {
		for _, dir := range dirs {
			if !exists(filepath.Join(dir, "written")) {
				return dir + " has not written its output", false
			}
		}
		return "", true
	})
}

// returns waits for the gate, which must not be held up by its reader.
func returns(t *testing.T, done <-chan []gate.Result) []gate.Result {
	t.Helper()
	select {
	case results := <-done:
		return results
	case <-time.After(30 * time.Second):
		t.Fatal("the gate has not returned")
		return nil
	}
}

func start(ctx context.Context, g gate.Gate) <-chan []gate.Result {
	done := make(chan []gate.Result, 1)
	go func() { done <- gate.Run(ctx, g) }()
	return done
}

func TestACancelIsNotHeldUpByAStalledReader(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	a := folders(t, "a", "b")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, gate.Gate{
		Commands: []gate.Command{
			in(a[0], flood+"; sleep 100"),
			// It is in another directory, and runs to its end.
			in(a[1], "while [ ! -e ../a/written ]; do sleep 0.01; done; "+flood),
		},
		Starter: host(), Output: stalled(t),
		BacklogBytes: 64 * 1024, PatienceDuration: 200 * time.Millisecond,
	})
	// Both commands write all of it, though nothing is read.
	written(t, a...)
	cancel()
	results := returns(t, done)
	if results[0].Outcome != gate.OutcomeCanceled || results[0].Undelivered == 0 || results[1].Undelivered == 0 {
		t.Errorf("results %+v", results)
	}
}

func TestATimeoutIsNotHeldUpByAStalledReader(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c := in(t.TempDir(), flood+"; sleep 100")
	c.Timeout = 5 * time.Second
	done := start(t.Context(), gate.Gate{
		Commands: []gate.Command{c}, Starter: host(), Output: stalled(t),
		BacklogBytes: 64 * 1024, PatienceDuration: 200 * time.Millisecond,
	})
	results := returns(t, done)
	if results[0].Outcome != gate.OutcomeTimedOut || results[0].Undelivered == 0 {
		t.Errorf("results %+v", results)
	}
}

// The commands have ended and their log is closed while the reader is stalled,
// and a cancel then ends the wait for it. Their results stand.
func TestAStalledReaderDoesNotHoldUpTheCommandsOrTheLog(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir, logs := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, gate.Gate{
		Commands: []gate.Command{in(dir, flood)}, Starter: host(), Output: stalled(t),
		Log: logTo(logs), BacklogBytes: 64 * 1024, PatienceDuration: 200 * time.Millisecond,
	})
	written(t, dir)
	finished(t, logs)
	cancel()
	results := returns(t, done)
	wantOutcomes(t, results, gate.OutcomePassed)
	if results[0].Undelivered == 0 {
		t.Errorf("results %+v", results)
	}
}

// A reader that falls behind loses lines, is told how many where they would have
// been, and the log has them.
func TestAReaderThatFallsBehindIsToldWhatItLost(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	logs := t.TempDir()
	release := make(chan struct{})
	var got []gate.Line
	done := start(t.Context(), gate.Gate{
		Commands:     []gate.Command{in(t.TempDir(), "i=0; while [ $i -lt 100 ]; do echo line$i; i=$((i+1)); done")},
		Starter:      host(),
		Log:          logTo(logs),
		BacklogBytes: 100,
		Output: func(l gate.Line) {
			<-release
			got = append(got, l)
		},
	})
	finished(t, logs)
	close(release)
	results := returns(t, done)
	said := texts(got, gate.StreamRatchet)
	delivered := len(texts(got, gate.StreamOut))
	want := []string{
		fmt.Sprintf("%d lines were not delivered, because the reader of this output was behind", 100-delivered),
		"the log has the lines that were not delivered",
	}
	if delivered == 0 || delivered == 100 || results[0].Undelivered != 100-delivered || !slices.Equal(said, want) {
		t.Errorf("%d delivered, %d lost, said %q", delivered, results[0].Undelivered, said)
	}
	if got := got[len(got)-1].Stream; got != gate.StreamRatchet {
		t.Errorf("the last line is of %s", got)
	}
	if n := strings.Count(read(t, logFile(t, logs)), " 1 out line"); n != 100 {
		t.Errorf("the log has %d lines", n)
	}
}

// A reader that takes its time over each line loses nothing, also after a
// timeout, and though all of it takes longer than the patience with a reader
// that takes nothing.
func TestASlowReaderLosesNothing(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	count := 0
	starter := writes(proc.Result{End: proc.EndTimedOut}, strings.Repeat("a\n", 60))
	results := gate.Run(t.Context(), gate.Gate{
		Commands:         []gate.Command{in(t.TempDir(), "true")},
		Starter:          starter,
		PatienceDuration: 2 * time.Second,
		Output: func(l gate.Line) {
			time.Sleep(50 * time.Millisecond)
			if l.Stream == gate.StreamOut {
				count++
			}
		},
	})
	if count != 60 || results[0].Undelivered != 0 {
		t.Errorf("%d lines, %+v", count, results[0])
	}
}

// After a cancel, a reader that goes on taking lines slowly is not waited for.
func TestACancelDoesNotWaitForASlowReader(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var once sync.Once
	done := start(ctx, gate.Gate{
		Commands:         []gate.Command{in(t.TempDir(), "true")},
		Starter:          writes(exitedZero, strings.Repeat("a\n", 10_000)),
		PatienceDuration: 200 * time.Millisecond,
		Output: func(gate.Line) {
			once.Do(cancel)
			time.Sleep(10 * time.Millisecond)
		},
	})
	results := returns(t, done)
	if results[0].Undelivered == 0 {
		t.Errorf("results %+v", results)
	}
}

// No call follows the one that was given up on.
func TestNothingIsCalledAfterAGiveUp(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release, returned := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	done := start(ctx, gate.Gate{
		Commands:         []gate.Command{in(t.TempDir(), "true")},
		Starter:          writes(exitedZero, "a\nb\n"),
		PatienceDuration: 50 * time.Millisecond,
		Done:             func(int, gate.Result) { calls.Add(1) },
		Output: func(gate.Line) {
			if calls.Add(1) == 1 {
				cancel()
				<-release
				close(returned)
			}
		},
	})
	results := returns(t, done)
	if results[0].Undelivered != 2 {
		t.Errorf("results %+v", results)
	}
	close(release)
	<-returned
	// Nothing shows that a call will not come, so it is given a moment.
	time.Sleep(100 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Errorf("%d calls", n)
	}
}

// A panic in a function of the caller stops the commands before Run panics.
func TestAPanicInAReaderStopsTheCommands(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, g := range map[string]gate.Gate{
		"Output": {
			Output: func(gate.Line) { panic("the reader broke") },
		},
		"Done": {
			Done: func(int, gate.Result) { panic("the reader broke") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			a := folders(t, "a", "b")
			g.Commands = []gate.Command{
				in(a[0], "echo $$ >pid; echo one; exec sleep 100"),
				in(a[1], "while [ ! -s ../a/pid ]; do sleep 0.01; done; echo two"),
			}
			g.Starter = host()
			returned := make(chan any, 1)
			go func() {
				defer func() { returned <- recover() }()
				gate.Run(t.Context(), g)
			}()
			select {
			case recovered := <-returned:
				if !strings.Contains(fmt.Sprint(recovered), "the reader broke") {
					t.Errorf("recovered %v", recovered)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("Run has not panicked")
			}
			pid, err := strconv.Atoi(strings.TrimSpace(read(t, filepath.Join(a[0], "pid"))))
			if err != nil || running(pid) {
				t.Errorf("the command %d was left running: %v", pid, err)
			}
		})
	}
}

// A line costs memory beyond its text, so empty lines count against the backlog
// too.
func TestEmptyLinesCountAgainstTheBacklog(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	got := 0
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		_, err := p.Stdout.Write([]byte(strings.Repeat("\n", 100_000)))
		close(release)
		return exitedZero, err
	})
	results := gate.Run(t.Context(), gate.Gate{
		Commands:     []gate.Command{in(t.TempDir(), "true")},
		Starter:      starter,
		BacklogBytes: 64 * 1024,
		Output: func(l gate.Line) {
			<-release
			if l.Stream == gate.StreamOut {
				got++
			}
		},
	})
	// Each line is charged at least 64 bytes, which is less than its event and
	// its Line take.
	if got == 0 || got > 64*1024/64 || results[0].Undelivered != 100_000-got {
		t.Errorf("%d lines held, %d undelivered", got, results[0].Undelivered)
	}
}

// The notice of a gap is where the gap is, and the lines after it follow.
func TestAGapInTheMiddleIsNotedWhereItIs(t *testing.T) {
	t.Parallel()

	at := map[string]chan struct{}{"a": make(chan struct{}), "b": make(chan struct{})}
	release := map[string]chan struct{}{"a": make(chan struct{}), "b": make(chan struct{})}
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		write := func(line string) { _, _ = p.Stdout.Write([]byte(line + "\n")) }
		write("a")
		<-at["a"]
		write("b")
		write("c") // over the backlog
		close(release["a"])
		// a has been delivered and no longer counts.
		<-at["b"]
		write("d")
		close(release["b"])
		return exitedZero, nil
	})
	var got []string
	gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{in(t.TempDir(), "true")},
		Starter:  starter,
		// Room for two short lines, and not for a third, whose overhead counts
		// before it is taken.
		BacklogBytes: 2*gate.LineCost("a") + 1,
		Output: func(l gate.Line) {
			got = append(got, l.Text)
			if reached := at[l.Text]; reached != nil {
				close(reached)
				<-release[l.Text]
			}
		},
	})
	want := []string{"a", "b", "1 lines were not delivered, because the reader of this output was behind", "d"}
	if !slices.Equal(got, want) {
		t.Errorf("lines %q", got)
	}
}

// The notice comes before the result of the command whose lines were left out.
// The command passes, so Ratchet narrates nothing after it.
func TestAGapIsNotedBeforeTheResult(t *testing.T) {
	t.Parallel()

	release, written := make(chan struct{}), make(chan struct{})
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		_, err := p.Stdout.Write([]byte("a\nb\n"))
		close(written)
		return exitedZero, err
	})
	var events []string
	go func() {
		<-written
		close(release)
	}()
	gate.Run(t.Context(), gate.Gate{
		Commands:     []gate.Command{in(t.TempDir(), "true")},
		Starter:      starter,
		BacklogBytes: 1,
		Output: func(l gate.Line) {
			<-release
			events = append(events, l.Text)
		},
		Done: func(int, gate.Result) { events = append(events, "done") },
	})
	want := []string{"a", "1 lines were not delivered, because the reader of this output was behind", "done"}
	if !slices.Equal(events, want) {
		t.Errorf("events %q", events)
	}
}

// The start of a split line can leave the tail before the line has ended.
func TestTheTailKeepsItsMarkWhenTheStartOfALineHasGone(t *testing.T) {
	t.Parallel()

	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		_, _ = p.Stdout.Write([]byte(strings.Repeat("x", 270*1024)))
		_, _ = p.Stderr.Write([]byte("e1\ne2\n"))
		_, _ = p.Stdout.Write([]byte("END\n"))
		return exitedOne, nil
	})
	results, _ := lines(t, starter, in(t.TempDir(), "false"))
	want := "e1\ne2\n[the start of a long line cut]\n" + strings.Repeat("x", 14*1024) + "END\n"
	if got := results[0].Tail; got != want {
		t.Errorf("%d bytes, %.80q", len(got), got)
	}
}

// Both streams of a command are written at once, and every reader of them gets
// one order.
func TestTheTwoStreamsHaveOneOrder(t *testing.T) {
	t.Parallel()

	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		var both sync.WaitGroup
		for name, to := range map[string]interface{ Write([]byte) (int, error) }{"o": p.Stdout, "e": p.Stderr} {
			both.Go(func() {
				for i := range 2000 {
					_, _ = fmt.Fprintf(to, "%s%d\n", name, i)
				}
			})
		}
		both.Wait()
		return exitedOne, nil
	})
	var delivered []string
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{in(t.TempDir(), "false")},
		Starter:  starter,
		Log:      logTo(t.TempDir()),
		Output: func(l gate.Line) {
			if l.Command == 1 {
				delivered = append(delivered, l.Text)
			}
		},
		PatienceDuration: time.Minute,
	})
	var logged []string
	for _, line := range strings.Split(read(t, results[0].Log), "\n") {
		if match := outputLine.FindStringSubmatch(line); match != nil && match[1] == "1" {
			logged = append(logged, match[3])
		}
	}
	tail := strings.Split(strings.TrimSuffix(results[0].Tail, "\n"), "\n")[1:]
	if len(delivered) != 4000 || !slices.Equal(logged, delivered) || !slices.Equal(tail, delivered[4000-len(tail):]) {
		t.Errorf("%d delivered, %d logged, %d in the tail", len(delivered), len(logged), len(tail))
	}
}

// A queue that is read from the front keeps its array, so what it has given up
// must not stay in it.
func TestWhatAQueueDropsIsNotHeld(t *testing.T) {
	t.Parallel()

	lines := []string{"a", "b"}
	rest := gate.Shift(lines)
	if !slices.Equal(rest, []string{"b"}) || lines[0] != "" {
		t.Errorf("rest %q, the array %q", rest, lines)
	}
}
