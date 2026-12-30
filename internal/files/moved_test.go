package files_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

// atStep returns a writer that acts the first time it reaches the step.
func atStep(step files.Step, act func()) files.Writer {
	done := false
	return files.Writer{
		Hook: func(s files.Step) {
			if s == step && !done {
				done = true
				act()
			}
		},
	}
}

// A program that takes no lock can change the file while a write is under way.
// The write makes its change again on what that program left.
func TestAChangeMadeByAnotherProgramDuringAWriteIsKept(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/7")

	// saves as an editor does, by renaming a new file over the old one.
	saves := func(t *testing.T, path string) {
		t.Helper()
		put(t, path+".new", "theirs\n")
		must(t, os.Rename(path+".new", path))
	}
	for name, c := range map[string]struct {
		// meanwhile is what the other program does.
		meanwhile func(t *testing.T, plan string)
		want      string
		mode      fs.FileMode
	}{
		"a save by rename": {
			meanwhile: saves,
			want:      "theirs\nours\n",
			mode:      0o644,
		},
		"a save in place": {
			meanwhile: func(t *testing.T, plan string) { put(t, plan, "theirs\n") },
			want:      "theirs\nours\n",
			mode:      0o644,
		},
		"a change of mode": {
			meanwhile: func(t *testing.T, plan string) { must(t, os.Chmod(plan, 0o600)) },
			want:      "one\nours\n",
			mode:      0o600,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, plan := folderWith(t)
			w := atStep(files.StepWritten, func() { c.meanwhile(t, plan) })

			must(t, w.Write(t.Context(), plan, adds("ours")))

			holds(t, plan, c.want)
			if got := statOf(t, plan).Mode(); got != c.mode {
				t.Errorf("mode %v, want %v", got, c.mode)
			}
			holdsOnly(t, dir, "plan.md")
		})
	}
}

func TestAFolderOrLinkChangedDuringAWriteIsFollowed(t *testing.T) {
	t.Parallel()

	t.Run("folder", func(t *testing.T) {
		t.Parallel()
		root, _ := folderWith(t)
		dir := filepath.Join(root, "plans")
		plan, moved := filepath.Join(dir, "plan.md"), filepath.Join(root, "moved")
		must(t, os.Mkdir(dir, 0o700))
		put(t, plan, "one\n")
		w := atStep(files.StepWritten, func() {
			must(t, os.Rename(dir, moved))
			must(t, os.Mkdir(dir, 0o700))
			// The same bytes, so only the folder shows the change.
			put(t, plan, "one\n")
		})

		must(t, w.Write(t.Context(), plan, adds("ours")))

		holds(t, plan, "one\nours\n")
		holds(t, filepath.Join(moved, "plan.md"), "one\n")
		holdsOnly(t, moved, "plan.md")
	})

	t.Run("link", func(t *testing.T) {
		t.Parallel()
		dir, old := folderWith(t)
		target, link := filepath.Join(dir, "target.md"), filepath.Join(dir, "link.md")
		put(t, target, "one\n")
		must(t, os.Symlink(old, link))
		w := atStep(files.StepWritten, func() {
			must(t, os.Remove(link))
			must(t, os.Symlink(target, link))
		})

		must(t, w.Write(t.Context(), link, adds("ours")))

		holds(t, target, "one\nours\n")
		holds(t, old, "one\n")
	})
}

func TestAFileThatKeepsChangingIsNotWritten(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	calls := 0

	err := files.Writer{}.Write(t.Context(), plan, func(content []byte) ([]byte, error) {
		calls++
		put(t, plan, strings.Repeat("theirs\n", calls))
		return append(content, "ours\n"...), nil
	})

	var unflushed *files.UnflushedError
	if err == nil || errors.As(err, &unflushed) || !strings.Contains(err.Error(), "nothing was written") ||
		!strings.Contains(err.Error(), plan) {
		t.Errorf("error %v", err)
	}
	if calls != 3 {
		t.Errorf("the change was made %d times", calls)
	}
	holds(t, plan, strings.Repeat("theirs\n", calls))
	holdsOnly(t, dir, "plan.md")
}
