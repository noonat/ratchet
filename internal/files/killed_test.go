//go:build linux || darwin

package files_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

func TestAWriterKilledBeforeItsRenameLeavesTheFile(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "CON-7/1")
	dir, plan := folderWith(t)
	holder := startHelper(t, helperModeStopWritten, plan)

	holder.kill(t)

	holds(t, plan, "one\n")
	left, err := filepath.Glob(filepath.Join(dir, files.TemporaryGlob))
	must(t, err)
	if len(left) != 1 {
		t.Fatalf("temporary files %q", left)
	}
	content, err := os.ReadFile(left[0])
	must(t, err)
	if string(content) != "one\nhelper\n" {
		t.Errorf("the temporary file holds %q", content)
	}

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
	holdsOnly(t, dir, "plan.md")
}
