package gate_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/proc"
)

var earlier = time.Date(2026, 3, 1, 10, 4, 5, 0, time.UTC)

// reused marks the command as one whose pass of earlier still holds.
func reused(c gate.Command) gate.Command {
	c.Reused = earlier
	return c
}

// A reused command is not started, and takes no part in what its directory does:
// a failure before it does not make it not run, and it does not end the group.
func TestAReusedCommandDoesNotRun(t *testing.T) {
	t.Parallel()

	dir := folders(t, "app")[0]
	var started []string
	starter := starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
		started = append(started, p.Command)
		if p.Command == "fails" {
			return proc.Result{End: proc.EndExited, Code: 1}, nil
		}
		return exitedZero, nil
	})
	var done []string
	var lines []gate.Line
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{
			reused(in(dir, "first")),
			in(dir, "second"),
			reused(in(dir, "third")),
			in(dir, "fails"),
			reused(in(dir, "after")),
			in(dir, "last"),
		},
		Starter: starter,
		Done:    func(_ int, r gate.Result) { done = append(done, r.Command.Run+" "+string(r.Outcome)) },
		Output:  func(l gate.Line) { lines = append(lines, l) },
	})
	wantOutcomes(
		t,
		results,
		gate.OutcomeReused,
		gate.OutcomePassed,
		gate.OutcomeReused,
		gate.OutcomeFailed,
		gate.OutcomeReused,
		gate.OutcomeNotRun,
	)
	if want := []string{"second", "fails"}; !slices.Equal(started, want) {
		t.Errorf("started %q, want %q", started, want)
	}
	want := []string{"first reused", "second passed", "third reused", "fails failed", "after reused", "last not-run"}
	if !slices.Equal(done, want) || len(lines) > 0 {
		t.Errorf("results given %q, lines %v", done, lines)
	}
}

// A cancel ends what would run. A reused pass was recorded before it.
func TestACancelLeavesAReusedCommand(t *testing.T) {
	t.Parallel()

	dir := folders(t, "app")[0]
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	results := gate.Run(ctx, gate.Gate{
		Commands: []gate.Command{in(dir, "one"), reused(in(dir, "two"))},
		Starter: starterFunc(func(context.Context, gate.Process) (proc.Result, error) {
			t.Error("a command was started")
			return exitedZero, nil
		}),
	})
	wantOutcomes(t, results, gate.OutcomeCanceled, gate.OutcomeReused)
}

func TestAReusedPassInJSON(t *testing.T) {
	t.Parallel()

	logs := t.TempDir()
	dir := folders(t, "app")[0]
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{reused(in(dir, "make check"))},
		Starter:  starterFunc(func(context.Context, gate.Process) (proc.Result, error) { return exitedZero, nil }),
		Log:      logTo(logs),
	})
	encoded, err := json.Marshal(gate.Runs(results))
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"command":"make check","repo":"app","dir":"app","outcome":"reused","seconds":0,"at":"2026-03-01T10:04:05Z"}]`
	if string(encoded) != want {
		t.Errorf("JSON %s, want %s", encoded, want)
	}
	// Nothing ran, so there is no gate run to log (GATE-16).
	if entries, err := os.ReadDir(logs); err != nil || len(entries) > 0 {
		t.Errorf("logs %v %v", entries, err)
	}
}

// The log of a gate that ran one command names the reused one too, and only the
// command that ran has the log.
func TestTheLogOfAGateWithAReusedPass(t *testing.T) {
	t.Parallel()

	logs := t.TempDir()
	dir := folders(t, "app")[0]
	results := gate.Run(t.Context(), gate.Gate{
		Commands: []gate.Command{reused(in(dir, "make check")), in(dir, "make lint")},
		Starter:  starterFunc(func(context.Context, gate.Process) (proc.Result, error) { return exitedZero, nil }),
		Log:      logTo(logs),
	})
	if results[0].Log != "" || results[1].Log == "" {
		t.Fatalf("logs %q and %q", results[0].Log, results[1].Log)
	}
	log := read(t, results[1].Log)
	for _, want := range []string{`"command":"make check"`, `"outcome":"reused"`, `"outcome":"passed"`} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %s:\n%s", want, log)
		}
	}
}
