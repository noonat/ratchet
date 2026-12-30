package gate_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	locks "github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

const slotHelper = "gate-slot-helper"

// runSlotHelper is either a separate process holding a slot until its test
// releases it, or a nested gate started by an outer gate's shell.
func runSlotHelper(dir, name string) int {
	env := os.Environ()
	var starter gate.Starter = gate.Host{Env: env}
	if name != "nested" {
		starter = starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
			_, _ = fmt.Fprintln(os.Stdout, strings.Join(p.Set, " "))
			_, err := io.Copy(io.Discard, os.Stdin)
			return exitedZero, err
		})
	}
	results, err := gate.RunWithSlots(context.Background(), gate.Gate{
		Commands: []gate.Command{in(dir, `printf 'nested=%s\n' "$RATCHET_GATE_SLOT"`)},
		Starter:  starter,
		Output:   func(line gate.Line) { _, _ = fmt.Fprintln(os.Stdout, line.Text) },
	}, gate.SlotScope{Env: env, Directory: dir, Workspace: name})
	if err != nil || !slices.Equal(outcomes(results), []gate.Outcome{gate.OutcomePassed}) {
		fmt.Fprintln(os.Stderr, results, err)
		return 1
	}
	return 0
}

type slotChild struct {
	process *os.Process
	input   io.WriteCloser
	waited  chan struct{}
	err     error
}

func startSlotChild(t *testing.T, dir, name string, env []string, wantSlot string) *slotChild {
	t.Helper()
	child := exec.CommandContext(t.Context(), os.Args[0], slotHelper, dir, name)
	child.Env, child.Stderr = env, os.Stderr
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	c := &slotChild{process: child.Process, input: input, waited: make(chan struct{})}
	lines := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(out)
		if scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
		_, _ = io.Copy(io.Discard, out)
		c.err = child.Wait()
		close(c.waited)
	}()
	t.Cleanup(func() {
		_ = c.input.Close()
		_ = c.process.Kill()
		<-c.waited
	})
	if line := slotTestReceive(t, lines); !strings.Contains(line, "RATCHET_GATE_SLOT="+wantSlot) {
		t.Fatalf("the slot holder printed %q, want slot %s", line, wantSlot)
	}
	return c
}

func slotTestReceive[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a gate slot test")
		var zero T
		return zero
	}
}

func slotState(t *testing.T, limit string) (string, []string) {
	t.Helper()
	state := t.TempDir()
	return state, append(os.Environ(), "XDG_STATE_HOME="+state, "RATCHET_GATE_SLOTS="+limit)
}

// envWithout drops the named variables from the process environment and
// points the state folder at state, so a test can start with no slot limit
// or no home at all.
func envWithout(state string, drop ...string) []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !slices.Contains(drop, key) {
			env = append(env, entry)
		}
	}
	if state != "" {
		env = append(env, "XDG_STATE_HOME="+state)
	}
	return env
}

type slotResult struct {
	results []gate.Result
	err     error
}

func startSlotGate(ctx context.Context, config gate.SlotScope, g gate.Gate) <-chan slotResult {
	done := make(chan slotResult, 1)
	go func() {
		results, err := gate.RunWithSlots(ctx, g, config)
		done <- slotResult{results: results, err: err}
	}()
	return done
}

func TestAGateWaitsForAMachineSlot(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/1")
	testutil.Covers(t, "GATE-11/1")
	state, env := slotState(t, "1")
	firstDir, nextDir := t.TempDir(), t.TempDir()
	child := startSlotChild(t, firstDir, "first workspace", env, "1")
	slotFile := filepath.Join(state, "ratchet", "slots", "1")
	var metadata struct {
		PID       int
		Started   time.Time
		Directory string
		Workspace string
	}
	if err := json.Unmarshal([]byte(read(t, slotFile)), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.PID != child.process.Pid || metadata.Started.IsZero() ||
		metadata.Directory != firstDir || metadata.Workspace != "first workspace" {
		t.Fatalf("slot metadata %+v", metadata)
	}

	lines := make(chan string, 8)
	started := make(chan []string, 1)
	done := startSlotGate(t.Context(), gate.SlotScope{Env: env, Directory: nextDir, Workspace: "second workspace"}, gate.Gate{
		Commands: []gate.Command{in(nextDir, "true")},
		Starter: starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
			started <- p.Set
			return exitedZero, nil
		}),
		Output: func(line gate.Line) { lines <- line.Text },
	})
	waiting := slotTestReceive(t, lines)
	for _, want := range []string{"waiting for a gate slot", "1 of 1 in use", `"first workspace" has held a slot for `} {
		if !strings.Contains(waiting, want) {
			t.Errorf("waiting message %q does not contain %q", waiting, want)
		}
	}
	select {
	case <-started:
		t.Fatal("the second gate started while the first held the only slot")
	default:
	}
	if err := child.input.Close(); err != nil {
		t.Fatal(err)
	}
	slotTestReceive(t, child.waited)
	if child.err != nil {
		t.Fatal(child.err)
	}
	if got := slotTestReceive(t, lines); got != "acquired gate slot 1" {
		t.Fatalf("message %q, want the acquired slot", got)
	}
	if set := slotTestReceive(t, started); !slices.Contains(set, "RATCHET_GATE_SLOT=1") {
		t.Errorf("command received %q, want slot 1", set)
	}
	result := slotTestReceive(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	wantOutcomes(t, result.results, gate.OutcomePassed)
	if got := read(t, slotFile); got != "" {
		t.Errorf("released slot contains %q", got)
	}
}

func TestAKilledGateLeavesItsSlotFreeAndUnnamed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/2")
	testutil.Covers(t, "GATE-11/2")
	testutil.Covers(t, "GATE-11/3")
	state, env := slotState(t, "1")
	dir := t.TempDir()
	child := startSlotChild(t, dir, "killed workspace", env, "1")
	if err := child.process.Kill(); err != nil {
		t.Fatal(err)
	}
	slotTestReceive(t, child.waited)
	if child.err == nil {
		t.Fatal("killed gate returned success")
	}

	// Another process can have taken the slot but not yet replaced the old
	// JSON. A waiter reports that its holder is starting.
	slotFile := filepath.Join(state, "ratchet", "slots", "1")
	lock, got, err := locks.TrySlotLock(slotFile)
	if err != nil || !got {
		t.Fatalf("killed gate still holds the slot: %v", err)
	}
	defer func() {
		if lock != nil {
			locks.ReleaseRunLock(lock)
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lines := make(chan string, 8)
	g := gate.Gate{
		Commands: []gate.Command{in(dir, "true")},
		Starter:  host(),
		Output:   func(line gate.Line) { lines <- line.Text },
	}
	config := gate.SlotScope{Env: env}
	waiter := startSlotGate(ctx, config, g)
	line := slotTestReceive(t, lines)
	if strings.Contains(line, "killed workspace") || !strings.Contains(line, "a holder is starting") {
		t.Errorf("waiting message %q, want a holder that is starting", line)
	}
	cancel()
	if result := slotTestReceive(t, waiter); !errors.Is(result.err, context.Canceled) || len(result.results) != 0 {
		t.Errorf("canceled waiter: %+v", result)
	}
	locks.ReleaseRunLock(lock)
	lock = nil
	results, err := gate.RunWithSlots(t.Context(), g, config)
	if err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, results, gate.OutcomePassed)
	if len(lines) != 0 {
		t.Errorf("a free slot printed %q", <-lines)
	}
}

func TestANestedGateKeepsTheOuterSlot(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/3")
	_, env := slotState(t, "1")
	dir := t.TempDir()
	env = append(env, "GATE_SLOT_HELPER="+os.Args[0])
	var output []string
	c := in(dir, `"$GATE_SLOT_HELPER" gate-slot-helper "$PWD" nested`)
	c.Timeout = 5 * time.Second
	results, err := gate.RunWithSlots(t.Context(), gate.Gate{
		Commands: []gate.Command{c},
		Starter:  gate.Host{Env: env},
		Output:   func(line gate.Line) { output = append(output, line.Text) },
	}, gate.SlotScope{Env: env})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, results, gate.OutcomePassed)
	if !slices.Equal(output, []string{"nested=1"}) {
		t.Errorf("nested gate output %q, want the inherited slot and no wait", output)
	}
}

// The default limit is two: with no RATCHET_GATE_SLOTS, two holders fill it
// and a third gate waits for one of them to release.
func TestTheDefaultLimitIsTwo(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/1")
	state := t.TempDir()
	env := envWithout(state, "RATCHET_GATE_SLOTS", "RATCHET_GATE_SLOT")
	firstDir, secondDir, nextDir := t.TempDir(), t.TempDir(), t.TempDir()
	first := startSlotChild(t, firstDir, "first workspace", env, "1")
	second := startSlotChild(t, secondDir, "second workspace", env, "2")

	lines := make(chan string, 8)
	started := make(chan []string, 1)
	done := startSlotGate(t.Context(), gate.SlotScope{Env: env, Directory: nextDir, Workspace: "third workspace", Poll: 10 * time.Millisecond}, gate.Gate{
		Commands: []gate.Command{in(nextDir, "true")},
		Starter: starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
			started <- p.Set
			return exitedZero, nil
		}),
		Output: func(line gate.Line) { lines <- line.Text },
	})
	waiting := slotTestReceive(t, lines)
	if !strings.Contains(waiting, "2 of 2 in use") {
		t.Fatalf("waiting message %q, want 2 of 2 in use", waiting)
	}
	if err := first.input.Close(); err != nil {
		t.Fatal(err)
	}
	slotTestReceive(t, first.waited)
	// The waiter may print again while the first holder goes, before it
	// takes the slot.
	for got := slotTestReceive(t, lines); got != "acquired gate slot 1"; got = slotTestReceive(t, lines) {
	}
	if set := slotTestReceive(t, started); !slices.Contains(set, "RATCHET_GATE_SLOT=1") {
		t.Errorf("command received %q, want slot 1", set)
	}
	result := slotTestReceive(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	wantOutcomes(t, result.results, gate.OutcomePassed)
	if err := second.input.Close(); err != nil {
		t.Fatal(err)
	}
	slotTestReceive(t, second.waited)
}

// A waiter prints again when the holders change, not only the first time.
func TestAWaitingGatePrintsAgainWhenHoldersChange(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-11/1")
	_, env := slotState(t, "2")
	firstDir, secondDir, nextDir := t.TempDir(), t.TempDir(), t.TempDir()
	first := startSlotChild(t, firstDir, "first workspace", env, "1")
	second := startSlotChild(t, secondDir, "second workspace", env, "2")

	lines := make(chan string, 8)
	started := make(chan []string, 1)
	done := startSlotGate(t.Context(), gate.SlotScope{Env: env, Directory: nextDir, Workspace: "third workspace", Poll: time.Second}, gate.Gate{
		Commands: []gate.Command{in(nextDir, "true")},
		Starter: starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
			started <- p.Set
			return exitedZero, nil
		}),
		Output: func(line gate.Line) { lines <- line.Text },
	})
	if waiting := slotTestReceive(t, lines); !strings.Contains(waiting, "2 of 2 in use") {
		t.Fatalf("waiting message %q, want 2 of 2 in use", waiting)
	}
	// Replace the first holder. The waiter polls once a second, so the
	// replacement takes the slot before the waiter looks again.
	if err := first.input.Close(); err != nil {
		t.Fatal(err)
	}
	replacement := startSlotChild(t, firstDir, "replacement workspace", env, "1")
	slotTestReceive(t, first.waited)
	again := slotTestReceive(t, lines)
	if !strings.Contains(again, "2 of 2 in use") || !strings.Contains(again, `"replacement workspace"`) {
		t.Fatalf("second waiting message %q, want the replacement named", again)
	}
	if err := replacement.input.Close(); err != nil {
		t.Fatal(err)
	}
	slotTestReceive(t, replacement.waited)
	if got := slotTestReceive(t, lines); got != "acquired gate slot 1" {
		t.Fatalf("message %q, want the acquired slot", got)
	}
	if set := slotTestReceive(t, started); !slices.Contains(set, "RATCHET_GATE_SLOT=1") {
		t.Errorf("command received %q, want slot 1", set)
	}
	result := slotTestReceive(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	wantOutcomes(t, result.results, gate.OutcomePassed)
	if err := second.input.Close(); err != nil {
		t.Fatal(err)
	}
	slotTestReceive(t, second.waited)
}

// One gate takes one slot however many directories it runs in.
func TestOneSlotForManyDirectories(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/1")
	state, env := slotState(t, "1")
	dirs := folders(t, "app", "web")
	started := make(chan []string, 2)
	var lines []string
	results, err := gate.RunWithSlots(t.Context(), gate.Gate{
		Commands: []gate.Command{in(dirs[0], "true"), in(dirs[1], "true")},
		Starter: starterFunc(func(_ context.Context, p gate.Process) (proc.Result, error) {
			started <- p.Set
			return exitedZero, nil
		}),
		Output: func(line gate.Line) { lines = append(lines, line.Text) },
	}, gate.SlotScope{Env: env, Directory: dirs[0]})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, results, gate.OutcomePassed, gate.OutcomePassed)
	for range 2 {
		if set := slotTestReceive(t, started); !slices.Contains(set, "RATCHET_GATE_SLOT=1") {
			t.Errorf("command received %q, want slot 1", set)
		}
	}
	if len(lines) != 0 {
		t.Errorf("a gate that waited for no slot printed %q", lines)
	}
	if got := read(t, filepath.Join(state, "ratchet", "slots", "1")); got != "" {
		t.Errorf("released slot contains %q", got)
	}
}

// A gate that runs nothing takes no slot and needs no state folder, but an
// invalid limit still fails it.
func TestAnAllReusedGateTakesNoSlot(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/4")
	testutil.Covers(t, "GATE-10/6")
	dir := t.TempDir()
	never := starterFunc(func(_ context.Context, _ gate.Process) (proc.Result, error) {
		t.Error("a reused command started")
		return exitedZero, nil
	})
	_, err := gate.RunWithSlots(t.Context(), gate.Gate{
		Commands: []gate.Command{reused(in(dir, "true"))},
		Starter:  never,
	}, gate.SlotScope{Env: envWithout("", "HOME", "XDG_STATE_HOME", "RATCHET_GATE_SLOTS", "RATCHET_GATE_SLOT")})
	if err != nil {
		t.Fatalf("an all-reused gate with no state folder: %v", err)
	}
	_, err = gate.RunWithSlots(t.Context(), gate.Gate{
		Commands: []gate.Command{reused(in(dir, "true"))},
		Starter:  never,
	}, gate.SlotScope{Env: append(envWithout("", "HOME", "XDG_STATE_HOME", "RATCHET_GATE_SLOTS", "RATCHET_GATE_SLOT"), "RATCHET_GATE_SLOTS=two")})
	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeBadSettings {
		t.Fatalf("invalid limit on an all-reused gate: %v", err)
	}
}
