package engine_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// helper is a test binary run again, which waits to be let go.
type helper struct {
	cmd    *exec.Cmd
	input  io.Closer
	errors *bytes.Buffer
}

// startHelper returns a helper that says it is ready.
func startHelper(t *testing.T, variables ...string) helper {
	t.Helper()
	h := helper{
		cmd:    exec.Command(os.Args[0]),
		errors: &bytes.Buffer{},
	}
	// A race binary otherwise sleeps a second as it exits.
	h.cmd.Env = append(append(os.Environ(), "GORACE=atexit_sleep_ms=0"), variables...)
	h.cmd.Stderr = h.errors
	input, err := h.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	h.input = input
	output, err := h.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = input.Close()
		_ = h.cmd.Wait()
	})
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != ready+"\n" {
		t.Fatalf("the helper said %q: %v %s", line, err, h.errors)
	}
	return h
}

// Processes that give the acks of a step at once close it exactly once, and
// each ack has one row, also when two give the same one.
func TestAcksOfManyProcessesCloseTheStepOnce(t *testing.T) {
	t.Parallel()

	const names = 6
	var declared []string
	for i := range names {
		declared = append(declared, "ack-"+strconv.Itoa(i))
	}
	q := folder(t, map[string]string{"a.md": text(
		"9",
		"",
		"# Acked\n\n## Step\n\n```ratchet\nacks: ["+strings.Join(declared, ", ")+"]\n```\n\n- [x] Do\n",
	)})
	q.Plan = filepath.Join(q.Dir, "a.md")
	read := func() *plan.Plan {
		content, err := os.ReadFile(q.Plan)
		if err != nil {
			t.Fatal(err)
		}
		return plan.Parse(content)
	}
	step := read().Steps()[0].ID
	report, err := engine.Engine{}.CloseStep(t.Context(), q, engine.StepClose{
		Step: step,
		Caller: engine.Caller{
			By: plan.RoleAgent,
		},
	})
	if err != nil || !report.Document.Results[0].OK {
		t.Fatal(err, report)
	}

	var helpers []helper
	for _, name := range slices.Concat(declared, declared[:names/2]) {
		helpers = append(helpers, startHelper(
			t,
			helperPathVariable+"="+q.Plan,
			helperStepVariable+"="+step,
			helperAckVariable+"="+name,
		))
	}
	for _, h := range helpers {
		if err := h.input.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range helpers {
		if err := h.cmd.Wait(); err != nil {
			t.Errorf("%v: %s", err, h.errors)
		}
	}

	var acks []string
	closes := 0
	for _, row := range read().Rows {
		switch row.Event {
		case plan.EventAck:
			acks = append(acks, row.Ack)
		case plan.EventClose:
			closes++
			if len(row.Acks) != names {
				t.Errorf("counted %q", row.Acks)
			}
		default:
		}
	}
	slices.Sort(acks)
	if !slices.Equal(acks, declared) || closes != 1 {
		t.Errorf("acks %q, %d closes", acks, closes)
	}
}

// runLock is the lock file of a run on the plan, in a state folder of the
// test's (CON-8).
func runLock(t *testing.T, file string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(file)
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte(resolved))
	runs := filepath.Join(t.TempDir(), "ratchet", "runs")
	if err := os.MkdirAll(runs, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(runs, hex.EncodeToString(key[:])+".lock")
}

// seen reports a run that holds the lock file, by a shared flock as CON-8 has a
// command take it.
func seen(lock string) func(string) (*api.Run, error) {
	return func(string) (*api.Run, error) {
		f, err := os.Open(lock)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return &api.Run{}, nil
		}
		return nil, err
	}
}

// wantNothingNamed checks that the refusal names no command that no output
// names while a run holds the plan (RUN-2).
func wantNothingNamed(t *testing.T, refusal *api.Refusal) {
	t.Helper()
	said := refusal.Message + strings.Join(refusal.Fix, " ")
	if strings.Contains(said, "plan append") || strings.Contains(said, "ratchet done") {
		t.Errorf("refusal %q %q", refusal.Message, refusal.Fix)
	}
}

func TestAnAckWhileARunHoldsThePlan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		caller  engine.Caller
		refused bool
	}{
		{
			name: "an agent's",
			caller: engine.Caller{
				By: plan.RoleAgent,
			},
			refused: true,
		},
		{
			name: "a tool's, for a user",
			caller: engine.Caller{
				By:      plan.RoleUser,
				Via:     "boss",
				ByGiven: true,
			},
			refused: true,
		},
		{
			name: "a user's",
			caller: engine.Caller{
				By: plan.RoleUser,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := waiting(t)
			lock := runLock(t, c.plan)
			startHelper(t, helperLockVariable+"="+lock)
			c.engine.Run = seen(lock)
			before := c.read()
			// The files changed, so the gate has to run for the close.
			c.write("app/main", "2")
			report := c.doneWith(t.Context(), engine.StepClose{
				Step:   c.id(closeShip),
				Acks:   []string{"tearout-matched"},
				Caller: tt.caller,
			})
			if !tt.refused {
				c.wantClosed(report, "closed")
				return
			}
			wantNothingNamed(t, c.wantNoAck(report, api.CodeNotAllowed))
			if c.read() != before || len(c.ran) != 0 {
				t.Errorf("ran %q, or the plan changed", c.ran)
			}
		})
	}
}

// A run can start while the gate of an agent's ack runs, and can hold the plan
// when a user's ack fails.
func TestARunAndTheGateOfAnAck(t *testing.T) {
	t.Parallel()

	for _, by := range []plan.Role{plan.RoleAgent, plan.RoleUser} {
		c := waiting(t)
		c.write("app/main", "2")
		if by == plan.RoleUser {
			c.codes = map[string]int{"make check": 1}
		}
		lock := runLock(t, c.plan)
		c.engine.Run = seen(lock)
		c.during = func(string) { startHelper(t, helperLockVariable+"="+lock) }
		report := c.doneWith(context.Background(), engine.StepClose{
			Step: c.id(closeShip),
			Acks: []string{"tearout-matched"},
			Caller: engine.Caller{
				By: by,
			},
		})
		code := api.CodeHeldByRun
		if by == plan.RoleUser {
			code = api.CodeGateFailed
		}
		refusal := c.wantNoAck(report, code)
		wantNothingNamed(t, refusal)
		if by == plan.RoleUser && !strings.Contains(refusal.Message, "the run closes the step") {
			t.Errorf("message %q", refusal.Message)
		}
		// The gate's rows are kept.
		c.wantRows(plan.EventGate, plan.EventChecked, plan.EventGate)
	}
}

// No refusal names a command that a run holds back, whoever it is for.
func TestARefusalDuringARunNamesNoCommandThatItHoldsBack(t *testing.T) {
	t.Parallel()

	c := newClose(t)
	lock := runLock(t, c.plan)
	startHelper(t, helperLockVariable+"="+lock)
	c.engine.Run = seen(lock)
	// The step is not said to be done, which names done without a run.
	early := c.refusedAck(c.ack(closeShip, "tearout-matched"), api.CodeAckTooEarly)
	wantNothingNamed(t, early)
	if len(early.Fix) != 0 || !strings.Contains(early.Message, "the run closes the step") {
		t.Errorf("refusal %q %q", early.Message, early.Fix)
	}
	c.append(closeShip, plan.Row{
		At:     at(0),
		Event:  plan.EventPark,
		By:     plan.RoleUser,
		Reason: "set aside",
	})
	wantNothingNamed(t, c.refusedAck(c.ack(closeShip, "tearout-matched"), api.CodeParked))
}
