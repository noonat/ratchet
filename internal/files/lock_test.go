//go:build linux || darwin

package files_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

// long is a lock wait that no test reaches.
const long = time.Hour

// short is a lock wait that a test sits through.
const short = 50 * time.Millisecond

// holdLock takes the lock on the folder of path with a write of this process,
// and returns a function that lets the write finish. A flock belongs to the
// open descriptor, so it excludes the test's other writes.
func holdLock(t *testing.T, path string) (release func()) {
	t.Helper()
	held, released, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- files.Writer{}.Write(context.Background(), path, func(content []byte) ([]byte, error) {
			close(held)
			<-released
			return content, nil
		})
	}()
	release = sync.OnceFunc(func() {
		close(released)
		if err := <-done; err != nil {
			t.Error("the write that held the lock:", err)
		}
	})
	t.Cleanup(release)
	receive(t, held, "the lock")
	return release
}

func receive[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	var got T
	testutil.Wait(t, func() (string, bool) {
		select {
		case got = <-c:
			return what, true
		default:
			return "no " + what, false
		}
	})
	return got
}

// waiting starts a write, and returns once it has found the lock held. The
// channel gets the write's result.
func waiting(t *testing.T, path string, change files.ChangeFunc) <-chan error {
	t.Helper()
	busy, done := make(chan struct{}), make(chan error, 1)
	var once sync.Once
	w := files.Writer{
		LockWait: long,
		Hook: func(s files.Step) {
			if s == files.StepWaiting {
				once.Do(func() { close(busy) })
			}
		},
	}
	ctx := t.Context()
	go func() { done <- w.Write(ctx, path, change) }()
	receive(t, busy, "wait for the lock")
	return done
}

func TestTheLockIsOnTheFolderOfTheTarget(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-2/1")
	dir, plan := folderWith(t)
	second := filepath.Join(dir, "second.md")
	put(t, second, "one\n")
	other, elsewhere := folderWith(t)
	// A link in another folder to the second plan.
	link := filepath.Join(other, "link.md")
	must(t, os.Symlink(second, link))
	leftover := filepath.Join(dir, ".plan.md.ratchet-GGGGGGGGGGGGGGGGGGGGGGGGGG.tmp")
	holder := startHelper(t, helperModeHold, plan)
	put(t, leftover, "half")

	for _, path := range []string{second, link} {
		err := files.Writer{LockWait: short}.Write(t.Context(), path, adds("two"))
		if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "after waiting") {
			t.Errorf("a write in the locked folder: %v", err)
		}
	}
	holds(t, second, "one\n")
	// The holder's temporary file may be the one that is there.
	holds(t, leftover, "half")
	must(t, files.Writer{LockWait: short}.Write(t.Context(), elsewhere, adds("two")))
	holds(t, elsewhere, "one\ntwo\n")

	// A writer that waits longer is delayed, and then writes.
	done := waiting(t, second, adds("two"))
	holds(t, second, "one\n")
	must(t, holder.input.Close())
	must(t, receive(t, done, "result of the delayed write"))
	holds(t, second, "one\ntwo\n")
	holds(t, plan, "one\nhelper\n")
}

// The helper starts a child while it holds the lock. A child that inherited the
// descriptor would keep the folder locked after the helper is killed.
func TestAKilledHolderDoesNotDelayTheNextWrite(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "CON-2/2")
	_, plan := folderWith(t)
	holder := startHelper(t, helperModeHoldWithChild, plan)

	holder.kill(t)

	w := files.Writer{
		LockWait: short,
		Hook: func(s files.Step) {
			if s == files.StepWaiting {
				t.Error("the write waited")
			}
		},
	}
	must(t, w.Write(t.Context(), plan, adds("two")))
	holds(t, plan, "one\ntwo\n")
}

func TestTheLockWaitHasALimit(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	release := holdLock(t, plan)

	start := time.Now()
	err := files.Writer{LockWait: short}.Write(t.Context(), plan, adds("two"))
	// The upper bound tells the wait that was asked for from the default one,
	// and a loaded machine keeps it.
	if waited := time.Since(start); waited < short || waited > files.DefaultLockWait-time.Second {
		t.Errorf("waited %v, want about %v", waited, short)
	}
	if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "after waiting") {
		t.Errorf("error %v", err)
	}
	if files.DefaultLockWait != 5*time.Second {
		t.Error("the default wait is", files.DefaultLockWait)
	}

	// The zero value waits, too.
	w := files.Writer{
		Hook: func(s files.Step) {
			if s == files.StepWaiting {
				release()
			}
		},
	}
	must(t, w.Write(t.Context(), plan, adds("two")))
	holds(t, plan, "one\ntwo\n")
}

func TestACancelEndsTheLockWait(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	holdLock(t, plan)
	ctx, cancel := context.WithCancel(t.Context())
	w := files.Writer{LockWait: long, Hook: func(files.Step) { cancel() }}
	done := make(chan error, 1)
	go func() { done <- w.Write(ctx, plan, adds("two")) }()

	err := receive(t, done, "result of the canceled write")

	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
	holds(t, plan, "one\n")
}

func TestACanceledWriteWritesNothing(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)

	// Canceled before the write, and canceled during its change.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := files.Writer{}.Write(ctx, plan, func(content []byte) ([]byte, error) {
		t.Error("the change was made")
		return content, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("canceled first: %v", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	err = files.Writer{}.Write(ctx, plan, func(content []byte) ([]byte, error) {
		cancel()
		return append(content, "two\n"...), nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("canceled during the change: %v", err)
	}

	holds(t, plan, "one\n")
	holdsOnly(t, dir, "plan.md")
}

// seen returns a change that appends a line and records each content it gets.
func seen(contents *[]string) files.ChangeFunc {
	return func(content []byte) ([]byte, error) {
		*contents = append(*contents, string(content))
		return append(content, "two\n"...), nil
	}
}

// The write resolves the path before it waits for the lock, so it has to look
// again once it holds it. A change never gets the content of a file that the
// path no longer leads to.
func TestALinkRetargetedDuringTheWaitIsFollowed(t *testing.T) {
	t.Parallel()

	for name, sameFolder := range map[string]bool{"to another folder": false, "in the folder": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, old := folderWith(t)
			targetDir := dir
			if !sameFolder {
				targetDir, _ = folderWith(t)
			}
			target := filepath.Join(targetDir, "target.md")
			put(t, target, "new\n")
			link := filepath.Join(dir, "link.md")
			must(t, os.Symlink(old, link))
			release := holdLock(t, old)
			var contents []string
			done := waiting(t, link, seen(&contents))

			must(t, os.Remove(link))
			must(t, os.Symlink(target, link))
			release()

			must(t, receive(t, done, "result of the write"))
			holds(t, target, "new\ntwo\n")
			holds(t, old, "one\n")
			if !slices.Equal(contents, []string{"new\n"}) {
				t.Errorf("the change got %q", contents)
			}
		})
	}
}

func TestAFolderReplacedDuringTheWaitIsFollowed(t *testing.T) {
	t.Parallel()
	root, _ := folderWith(t)
	dir := filepath.Join(root, "plans")
	plan, moved := filepath.Join(dir, "plan.md"), filepath.Join(root, "moved")
	must(t, os.Mkdir(dir, 0o700))
	put(t, plan, "one\n")
	release := holdLock(t, plan)
	var contents []string
	done := waiting(t, plan, seen(&contents))

	must(t, os.Rename(dir, moved))
	must(t, os.Mkdir(dir, 0o700))
	put(t, plan, "new\n")
	release()

	must(t, receive(t, done, "result of the write"))
	holds(t, plan, "new\ntwo\n")
	holds(t, filepath.Join(moved, "plan.md"), "one\n")
	if !slices.Equal(contents, []string{"new\n"}) {
		t.Errorf("the change got %q", contents)
	}
}
