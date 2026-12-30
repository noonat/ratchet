package engine_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// The test binary runs again as a helper process with these variables, which
// marks one todo of a plan (ENG-9). Their names lack the RATCHET_ prefix, which
// testutil.Main clears.
const (
	helperPathVariable = "ENGINE_HELPER_PATH"
	helperTodoVariable = "ENGINE_HELPER_TODO"
)

// With these, the helper gives one ack on a step, or holds a lock file until
// its input is closed, as a run does (CON-8).
const (
	helperStepVariable = "ENGINE_HELPER_STEP"
	helperAckVariable  = "ENGINE_HELPER_ACK"
	helperLockVariable = "ENGINE_HELPER_LOCK"
)

// ready is the line a helper prints once it waits to be let go.
const ready = "ready"

func TestMain(m *testing.M) {
	var err error
	switch {
	case os.Getenv(helperLockVariable) != "":
		err = holdRun(os.Getenv(helperLockVariable))
	case os.Getenv(helperAckVariable) != "":
		err = helpAck(os.Getenv(helperPathVariable), os.Getenv(helperStepVariable), os.Getenv(helperAckVariable))
	case os.Getenv(helperPathVariable) != "":
		err = help(os.Getenv(helperPathVariable), os.Getenv(helperTodoVariable))
	default:
		testutil.Main(m)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// waitToBeLetGo says that the helper is ready, and waits for its input to be
// closed.
func waitToBeLetGo() error {
	fmt.Println(ready)
	_, err := io.Copy(io.Discard, os.Stdin)
	return err
}

// helpAck gives one ack, at the time that the other helpers give theirs.
func helpAck(path, step, name string) error {
	if err := waitToBeLetGo(); err != nil {
		return err
	}
	report, err := engine.Engine{}.CloseStep(
		context.Background(),
		scope.Request{Dir: filepath.Dir(path), Plan: path},
		engine.StepClose{
			Step: step,
			Acks: []string{name},
			Caller: engine.Caller{
				By: plan.RoleUser,
			},
			Env: os.Environ(),
		},
	)
	if err != nil {
		return err
	}
	if refusal := report.Document.Results[0].Error; refusal != nil {
		return refusal
	}
	return nil
}

// holdRun takes the lock of a run and keeps it until the helper is let go.
func holdRun(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	return waitToBeLetGo()
}

// help waits for its input to be closed, so that the helpers all write at once,
// and prints how long its write took.
func help(path, todo string) error {
	if err := waitToBeLetGo(); err != nil {
		return err
	}
	// The write is the engine's with a longer wait for the lock. The test of 40
	// processes is for lost changes, and how long the last of them waits depends
	// on the load of the machine and on how long a flush takes, which is under
	// the lock. This gets around no limit of the product: the 5 seconds have
	// tests of their own.
	start := time.Now()
	err := files.Writer{LockWait: time.Minute}.Write(context.Background(), path, plan.StartTodo(todo).Apply)
	fmt.Println(time.Since(start))
	return err
}
