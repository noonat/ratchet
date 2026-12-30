//go:build linux || darwin

package files_test

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

func TestAHardLinkMadeDuringAWriteIsSeen(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	also := filepath.Join(dir, "also.md")
	var once sync.Once

	w := atStep(files.StepWritten, func() { once.Do(func() { must(t, os.Link(plan, also)) }) })
	err := w.Write(t.Context(), plan, adds("two"))

	if err == nil || !strings.Contains(err.Error(), "hard links") {
		t.Errorf("error %v", err)
	}
	holds(t, plan, "one\n")
	holdsOnly(t, dir, "also.md", "plan.md")
}

func TestAGroupChangedDuringAWriteIsKept(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	groups, err := os.Getgroups()
	must(t, err)
	other := slices.IndexFunc(groups, func(g int) bool { return g != os.Getegid() })
	if other < 0 {
		t.Skip("the user is in one group only")
	}

	w := atStep(files.StepWritten, func() { must(t, os.Chown(plan, -1, groups[other])) })
	must(t, w.Write(t.Context(), plan, adds("two")))

	stat, ok := statOf(t, plan).Sys().(*syscall.Stat_t)
	if !ok || int(stat.Gid) != groups[other] {
		t.Errorf("group %v after a write, want %d", stat.Gid, groups[other])
	}
}

// Another program takes the name away while the change is made, and the write
// starts over rather than report a file that cannot be written.
func TestAFileMovedDuringTheChangeStartsOver(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		meanwhile func(t *testing.T, dir, plan string)
		// want is what the plan holds afterwards, and "" for a missing file.
		want string
	}{
		"deleted": {
			meanwhile: func(t *testing.T, _, plan string) { must(t, os.Remove(plan)) },
			want:      "",
		},
		"renamed to a backup": {
			meanwhile: func(t *testing.T, _, plan string) {
				must(t, os.Rename(plan, plan+"~"))
			},
			want: "",
		},
		"saved over a backup": {
			meanwhile: func(t *testing.T, _, plan string) {
				must(t, os.Rename(plan, plan+"~"))
				put(t, plan, "theirs\n")
			},
			want: "theirs\ntwo\n",
		},
		"swapped for an absolute link": {
			meanwhile: func(t *testing.T, dir, plan string) {
				target := filepath.Join(dir, "target.md")
				put(t, target, "linked\n")
				must(t, os.Remove(plan))
				must(t, os.Symlink(target, plan))
			},
			want: "linked\ntwo\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, plan := folderWith(t)
			var once sync.Once

			err := files.Writer{}.Write(t.Context(), plan, func(content []byte) ([]byte, error) {
				once.Do(func() { c.meanwhile(t, dir, plan) })
				return append(content, "two\n"...), nil
			})

			switch {
			case c.want != "":
				must(t, err)
				holds(t, plan, c.want)
			case !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "the file is missing"):
				t.Errorf("error %v", err)
			}
		})
	}
}

// The test reads what the wait asks its timer for, which the load of the
// machine does not change.
func TestTheLockIsTriedAtAShortInterval(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	release := holdLock(t, plan)
	var asked []time.Duration
	usual := func(d time.Duration) bool { return d >= 2*time.Millisecond && d <= 8*time.Millisecond }

	// A wait that does not use the timer is never released, and gives up.
	w := files.WithTimer(files.Writer{LockWait: time.Minute}, func(d time.Duration) <-chan time.Time {
		asked = append(asked, d)
		if len(asked) == 100 || !usual(d) {
			release()
		}
		return time.After(d)
	})
	must(t, w.Write(t.Context(), plan, adds("two")))

	// A shorter one wakes every waiter so often that the holder of the lock
	// waits for the CPU, and a longer one leaves the lock idle.
	for i, d := range asked {
		if !usual(d) || d != asked[0] {
			t.Fatalf("try %d waits %v, and the first %v", i, d, asked[0])
		}
	}
	if len(asked) < 100 {
		t.Fatalf("%d tries asked the timer", len(asked))
	}
}

// A child that was forked and has not reached its exec shares the descriptor of
// the lock, which closing the descriptor alone leaves locked.
func TestTheLockIsReleasedWhileChildrenStart(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	program, err := exec.LookPath("true")
	must(t, err)
	dir, plan := folderWith(t)
	folder, err := os.Open(dir)
	must(t, err)
	t.Cleanup(func() { _ = folder.Close() })

	ctx, stop := context.WithCancel(t.Context())
	var children sync.WaitGroup
	for range 3 {
		children.Go(func() {
			for ctx.Err() == nil {
				if err := exec.Command(program).Run(); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	defer children.Wait()
	defer stop()

	held := 0
	const writes = 300
	for range writes {
		must(t, files.Writer{}.Write(t.Context(), plan, adds("x")))
		err := syscall.Flock(int(folder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case errors.Is(err, syscall.EWOULDBLOCK):
			held++
		case err != nil:
			t.Fatal(err)
		default:
			must(t, syscall.Flock(int(folder.Fd()), syscall.LOCK_UN))
		}
	}
	if held > 0 {
		t.Errorf("the lock was held after %d of %d writes", held, writes)
	}
}

func TestACancelBeforeTheRenameWritesNothing(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	ctx, cancel := context.WithCancel(t.Context())

	err := atStep(files.StepWritten, cancel).Write(ctx, plan, adds("two"))

	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
	holds(t, plan, "one\n")
	holdsOnly(t, dir, "plan.md")
}

func TestAChangeThatReturnsNothingIsRefused(t *testing.T) {
	t.Parallel()

	for name, after := range map[string][]byte{"nil": nil, "no bytes": {}} {
		dir, plan := folderWith(t)
		err := files.Writer{}.Write(t.Context(), plan, func([]byte) ([]byte, error) { return after, nil })
		if err == nil || !strings.Contains(err.Error(), "no content") || !strings.Contains(err.Error(), plan) {
			t.Errorf("%s: %v", name, err)
		}
		holds(t, plan, "one\n")
		holdsOnly(t, dir, "plan.md")
	}
}

// The temporary file's name is 40 bytes longer than the file's, and a name has
// at most 255.
func TestAFileWithALongNameIsWritten(t *testing.T) {
	t.Parallel()

	for _, name := range []string{strings.Repeat("a", 252) + ".md", strings.Repeat("é", 125) + ".md"} {
		dir, _ := folderWith(t)
		plan := filepath.Join(dir, name)
		put(t, plan, "one\n")
		var temporary []string

		w := atStep(files.StepWritten, func() {
			entries, err := os.ReadDir(dir)
			must(t, err)
			for _, e := range entries {
				if files.IsTemporary(e.Name()) {
					temporary = append(temporary, e.Name())
				}
			}
		})
		must(t, w.Write(t.Context(), plan, adds("two")))

		holds(t, plan, "one\ntwo\n")
		if len(temporary) != 1 || !utf8.ValidString(temporary[0]) {
			t.Errorf("temporary files %q", temporary)
		}
	}
}
