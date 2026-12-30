//go:build linux || darwin

package files_test

import (
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
)

// The file is taken away after the temporary one is written, and the write
// starts over.
func TestAFileRemovedBeforeTheRenameStartsOver(t *testing.T) {
	t.Parallel()

	for name, recreate := range map[string]bool{"removed": false, "removed and made again": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, plan := folderWith(t)
			var once sync.Once
			w := files.Writer{
				Hook: func(s files.Step) {
					if s != files.StepWritten {
						return
					}
					once.Do(func() {
						must(t, os.Remove(plan))
						if recreate {
							put(t, plan, "theirs\n")
						}
					})
				},
			}

			err := w.Write(t.Context(), plan, adds("two"))

			if recreate {
				must(t, err)
				holds(t, plan, "theirs\ntwo\n")
			} else if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("error %v", err)
			}
		})
	}
}

// The write above reports a missing file either way, so the check before the
// rename is asked itself: a file that is gone when it looks may be back at the
// next attempt, as when git replaces one.
func TestTheCheckBeforeTheRenameStartsOverForAMissingFile(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)

	moved, err := files.MovedWhenRemoved(plan)
	must(t, err)
	if !moved {
		t.Error("the write would end there")
	}
}

func TestCreateRefusesAPathThatNamesNoFile(t *testing.T) {
	t.Parallel()
	dir, _ := folderWith(t)

	err := files.Writer{}.Create(t.Context(), dir+"/new/", adds("x"))

	if err == nil || !strings.Contains(err.Error(), "does not name a file") {
		t.Errorf("error %v", err)
	}
}

func TestCreateOfNoContentIsRefused(t *testing.T) {
	t.Parallel()

	for name, after := range map[string][]byte{"nil": nil, "no bytes": {}} {
		dir, plan := folderWith(t)
		err := files.Writer{}.Create(t.Context(), dir+"/new.md", func([]byte) ([]byte, error) { return after, nil })
		if err == nil || !strings.Contains(err.Error(), "no content") {
			t.Errorf("%s: %v", name, err)
		}
		holdsOnly(t, dir, "plan.md")
		holds(t, plan, "one\n")
	}
}
