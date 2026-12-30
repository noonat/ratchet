//go:build linux || darwin

package proc

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

// slowScan finds nothing, and takes longer than the wait after SIGKILL over the
// scan numbered at, as a scan of every process can on a loaded machine.
func slowScan(at int) finder {
	scans := 0
	return finder{
		marked: func(string) ([]int, error) {
			scans++
			if scans == at {
				time.Sleep(killWaitDuration + 200*time.Millisecond)
			}
			return nil, nil
		},
	}
}

// The pass that sends the first SIGKILL can begin long after it was due, and
// what it saw before it sent the signal says nothing about what outlived it.
func TestASlowScanIsNotAProcessThatOutlivedSIGKILL(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	t.Run("a marked process", func(t *testing.T) {
		testutil.Slow(t)
		t.Parallel()
		f := fake{endedBy: syscall.SIGKILL, delay: killWaitDuration + 200*time.Millisecond}
		left, err := f.finder().stop(0, "A=1", 10*time.Millisecond)
		if err != nil || left != nil {
			t.Errorf("sent %v, left %v: %v", f.calls, left, err)
		}
	})
	// Each is a child of the test that ignores SIGTERM, in a group of its own
	// or in the test's, where it is found by its id as one that left its group.
	for name, own := range map[string]bool{"the group": true, "a child outside its group": false} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "trap '' TERM; echo ready; exec sleep 30")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: own}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})
			if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
				t.Fatal(err)
			}
			left, err := slowScan(2).stop(cmd.Process.Pid, "A=1", 10*time.Millisecond)
			if err != nil || left != nil {
				t.Errorf("left %v: %v", left, err)
			}
		})
	}
}

// A process first found after others were killed has its own wait.
func TestAProcessFoundLateHasItsOwnWait(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var first time.Time
	kills := map[int]time.Time{}
	f := finder{
		marked: func(string) ([]int, error) {
			found := []int{noProcess}
			// The second appears half way through the first one's wait, and each
			// lasts for most of a wait of its own.
			if !first.IsZero() && time.Since(first) > killWaitDuration/2 {
				found = append(found, noProcess+1)
			}
			return slices.DeleteFunc(found, func(pid int) bool {
				at, killed := kills[pid]
				return killed && time.Since(at) > killWaitDuration*9/10
			}), nil
		},
		signal: func(pid int, _ string, sig syscall.Signal) (bool, error) {
			if _, done := kills[pid]; !done && sig == syscall.SIGKILL {
				kills[pid] = time.Now()
				if first.IsZero() {
					first = kills[pid]
				}
			}
			return true, nil
		},
	}
	left, err := f.stop(0, "A=1", 10*time.Millisecond)
	if err != nil || left != nil || len(kills) != 2 {
		t.Errorf("killed %d, left %v: %v", len(kills), left, err)
	}
}

// A process that forks as fast as it is killed gives the stop something new in
// every scan, and it still ends.
func TestAStopOfAProcessThatKeepsForkingEnds(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	next := noProcess
	f := finder{
		marked: func(string) ([]int, error) {
			next++
			return []int{next}, nil
		},
		signal: func(int, string, syscall.Signal) (bool, error) { return true, nil },
	}
	type stopped struct {
		left []int
		err  error
	}
	done := make(chan stopped, 1)
	began := time.Now()
	go func() {
		left, err := f.stop(0, "A=1", 10*time.Millisecond)
		done <- stopped{left: left, err: err}
	}()
	select {
	case s := <-done:
		if took := time.Since(began); s.err != nil || len(s.left) != 1 || took < killLimitDuration {
			t.Errorf("after %v, left %v: %v", took, s.left, s.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not end")
	}
}

// What a process writes while it is being stopped is read, however long the
// stop's scans take.
func TestOutputWrittenDuringASlowStopOfWhatHoldsItIsRead(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var out bytes.Buffer
	c := marking(t, "echo $$ >pid; (trap 'sleep 1.7; echo last; exit' TERM; echo ready; while :; do sleep 0.05; done) & exit 0")
	ready, last := make(chan struct{}), make(chan struct{})
	c.Mark, c.KillAfterDuration = false, 200*time.Millisecond
	c.Stdout = writerFunc(func(p []byte) (int, error) {
		if out.Len() == 0 {
			close(ready)
		}
		n, err := out.Write(p)
		if strings.HasSuffix(out.String(), "last\n") {
			close(last)
		}
		return n, err
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The cancel is for what is left holding the output, so the child is to
	// have exited.
	go func() {
		defer cancel()
		select {
		case <-ready:
		case <-t.Context().Done():
			return
		}
		testutil.Wait(t, func() (string, bool) {
			content, err := os.ReadFile(filepath.Join(c.Dir, "pid"))
			pid, bad := strconv.Atoi(strings.TrimSpace(string(content)))
			return "the child has not exited", err == nil && bad == nil && hasExited(pid)
		})
	}()
	// The first scan takes until the line has been read, so that SIGKILL is not
	// due before it is written. A stop that does not read it gives up here.
	scans := 0
	f := finder{
		marked: func(string) ([]int, error) {
			scans++
			if scans == 1 {
				select {
				case <-last:
				case <-time.After(10 * time.Second):
				}
			}
			return nil, nil
		},
	}
	result, err := runWith(ctx, c, f)
	if err != nil || result.Left != nil || out.String() != "ready\nlast\n" {
		t.Errorf("read %q, result %+v: %v", out.String(), result, err)
	}
}
