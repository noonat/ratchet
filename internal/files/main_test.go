package files_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

// The test binary runs again as a helper process with these variables (ENG-9).
// Their names lack the RATCHET_ prefix, which testutil.Main clears.
const (
	helperModeVariable = "FILES_HELPER_MODE"
	helperPathVariable = "FILES_HELPER_PATH"
)

// helperMode is what a helper process does.
type helperMode string

const (
	// helperModeHold writes a file and keeps the folder's lock until its input
	// is closed.
	helperModeHold helperMode = "hold"
	// helperModeHoldWithChild is helperModeHold that first starts a child,
	// which lives until the same input is closed.
	helperModeHoldWithChild helperMode = "hold-with-child"
	// helperModeStopWritten writes a temporary file, and stops before its
	// rename until it is killed or its input is closed.
	helperModeStopWritten helperMode = "stop-written"
	// helperModeWait only waits for its input to be closed.
	helperModeWait helperMode = "wait"
)

// holding is the line a helper prints once it holds the lock.
const holding = "holding"

func TestMain(m *testing.M) {
	if mode := helperMode(os.Getenv(helperModeVariable)); mode != "" {
		if err := help(mode, os.Getenv(helperPathVariable)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	testutil.Main(m)
}

func help(mode helperMode, path string) error {
	untilClosed := func() error {
		_, err := io.Copy(io.Discard, os.Stdin)
		return err
	}
	if mode == helperModeWait {
		return untilClosed()
	}
	if mode == helperModeStopWritten {
		var failed error
		w := files.Writer{
			Hook: func(s files.Step) {
				if s == files.StepWritten {
					fmt.Println(holding)
					failed = untilClosed()
				}
			},
		}
		err := w.Write(context.Background(), path, func(content []byte) ([]byte, error) {
			return append(content, "helper\n"...), nil
		})
		return errors.Join(err, failed)
	}
	return files.Writer{}.Write(context.Background(), path, func(content []byte) ([]byte, error) {
		if mode == helperModeHoldWithChild {
			child := helperCommand(helperModeWait, "")
			child.Stdin, child.Stdout = os.Stdin, os.Stdout
			if err := child.Start(); err != nil {
				return nil, err
			}
		}
		fmt.Println(holding)
		if err := untilClosed(); err != nil {
			return nil, err
		}
		return append(content, "helper\n"...), nil
	})
}

func helperCommand(mode helperMode, path string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperModeVariable+"="+string(mode), helperPathVariable+"="+path)
	cmd.Stderr = os.Stderr
	return cmd
}

// helper is a running helper process that holds a folder's lock.
type helper struct {
	cmd   *exec.Cmd
	input io.WriteCloser
	// killed is set when the test has killed the helper and waited for it.
	killed bool
}

// kill ends the helper with SIGKILL, and returns once it has exited.
func (h *helper) kill(t *testing.T) {
	t.Helper()
	must(t, h.cmd.Process.Kill())
	_, err := h.cmd.Process.Wait()
	must(t, err)
	h.killed = true
}

// startHelper starts a helper that writes the file, and returns once it holds
// the lock. The test's cleanup stops it and any child of it.
func startHelper(t *testing.T, mode helperMode, path string) *helper {
	t.Helper()
	cmd := helperCommand(mode, path)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &helper{cmd: cmd, input: input}
	lines := bufio.NewReader(output)
	t.Cleanup(func() {
		_ = input.Close()
		// The pipe ends when the helper and its child have both exited.
		_, _ = io.Copy(io.Discard, lines)
		if !h.killed {
			if err := cmd.Wait(); err != nil {
				t.Error("the helper:", err)
			}
		}
	})

	read := make(chan string, 1)
	go func() {
		line, _ := lines.ReadString('\n')
		read <- strings.TrimSuffix(line, "\n")
	}()
	testutil.Wait(t, func() (string, bool) {
		select {
		case line := <-read:
			if line != holding {
				t.Fatalf("the helper printed %q", line)
			}
			return line, true
		default:
			return "no line from the helper", false
		}
	})
	return h
}
