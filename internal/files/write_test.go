package files_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

// folderWith returns a new folder, with no symbolic link in its path, holding
// plan.md with the content "one\n" and the mode 0644.
func folderWith(t *testing.T) (dir, plan string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plan = filepath.Join(dir, "plan.md")
	put(t, plan, "one\n")
	return dir, plan
}

// put writes a file the way a program that takes no lock does, in place.
func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Error(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
	} else if string(got) != want {
		t.Errorf("%s holds %q, want %q", filepath.Base(path), got, want)
	}
}

func holdsOnly(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("the folder holds %q, want %q", names, want)
	}
}

func statOf(t *testing.T, path string) fs.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	must(t, err)
	return info
}

// adds returns a change that appends a line.
func adds(line string) files.ChangeFunc {
	return func(content []byte) ([]byte, error) {
		return append(content, line+"\n"...), nil
	}
}

func TestAWriteReplacesTheFile(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	before := statOf(t, plan)

	must(t, files.Writer{}.Write(t.Context(), plan, adds("two")))

	holds(t, plan, "one\ntwo\n")
	holdsOnly(t, dir, "plan.md")
	if os.SameFile(before, statOf(t, plan)) {
		t.Error("the file was written in place, where a reader can see half of it")
	}
}

func TestBothTheFileAndItsFolderAreFlushed(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	var flushed []string
	w := files.Writer{
		Sync: func(f *os.File) error {
			info, err := f.Stat()
			if err != nil {
				return err
			}
			content, err := os.ReadFile(plan)
			if err != nil {
				return err
			}
			what := "file"
			if info.IsDir() {
				what = "folder"
				if !os.SameFile(info, statOf(t, dir)) {
					t.Error("another folder was flushed")
				}
			}
			flushed = append(flushed, what+" while the plan holds "+string(content))
			return f.Sync()
		},
	}

	must(t, w.Write(t.Context(), plan, adds("two")))

	// The file is flushed before the rename, and the folder after it.
	want := []string{"file while the plan holds one\n", "folder while the plan holds one\ntwo\n"}
	if !slices.Equal(flushed, want) {
		t.Errorf("flushed %q, want %q", flushed, want)
	}
}

func TestAWriteThroughALinkChangesTheTarget(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/3")
	dir, plan := folderWith(t)
	other, _ := folderWith(t)
	// A relative link, to a link, to the plan.
	middle := filepath.Join(other, "middle")
	relative, err := filepath.Rel(other, plan)
	must(t, err)
	must(t, os.Symlink(relative, middle))
	link := filepath.Join(other, "link.md")
	must(t, os.Symlink("middle", link))

	must(t, files.Writer{}.Write(t.Context(), link, adds("two")))

	holds(t, plan, "one\ntwo\n")
	for _, p := range []string{link, middle} {
		if statOf(t, p).Mode()&fs.ModeSymlink == 0 {
			t.Errorf("%s is no longer a link", p)
		}
	}
	holdsOnly(t, dir, "plan.md")
	holdsOnly(t, other, "link.md", "middle", "plan.md")
}

func TestAWriteKeepsTheMode(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/4")

	// A umask narrows 0666 and 0660 for a new file.
	for _, mode := range []fs.FileMode{0o600, 0o666, 0o660, 0o755, 0o640 | fs.ModeSetgid} {
		_, plan := folderWith(t)
		must(t, os.Chmod(plan, mode))

		must(t, files.Writer{}.Write(t.Context(), plan, adds("two")))

		if got := statOf(t, plan).Mode(); got != mode {
			t.Errorf("mode %v after a write, want %v", got, mode)
		}
	}
}

func TestAWriteKeepsTheGroup(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	groups, err := os.Getgroups()
	must(t, err)
	other := slices.IndexFunc(groups, func(g int) bool { return g != os.Getegid() })
	if other < 0 {
		t.Skip("the user is in one group only")
	}
	must(t, os.Chown(plan, -1, groups[other]))

	must(t, files.Writer{}.Write(t.Context(), plan, adds("two")))

	stat, ok := statOf(t, plan).Sys().(*syscall.Stat_t)
	if !ok || int(stat.Gid) != groups[other] {
		t.Errorf("group %v after a write, want %d", stat.Gid, groups[other])
	}
}

func TestAChangeThatFailsLeavesTheFileAlone(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/5")
	dir, plan := folderWith(t)
	before := statOf(t, plan)
	refused := errors.New("no such todo")

	err := files.Writer{}.Write(t.Context(), plan, func(content []byte) ([]byte, error) {
		content[0] = 'X'
		return content, refused
	})

	if !errors.Is(err, refused) {
		t.Errorf("error %v", err)
	}
	holds(t, plan, "one\n")
	holdsOnly(t, dir, "plan.md")
	if !os.SameFile(before, statOf(t, plan)) {
		t.Error("the file was replaced")
	}
}

func TestAChangeThatChangesNothingWritesNothing(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	// A read-only file is not refused either, since nothing is written.
	must(t, os.Chmod(plan, 0o400))
	before := statOf(t, plan)
	w := files.Writer{
		Hook: func(s files.Step) {
			if s != files.StepLocked {
				t.Errorf("step %d", s)
			}
		},
	}

	must(t, w.Write(t.Context(), plan, func(content []byte) ([]byte, error) { return content, nil }))

	after := statOf(t, plan)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Error("the file was written")
	}
	holdsOnly(t, dir, "plan.md")
}

// A change may edit the bytes it gets in place, so the write compares its
// result with a copy.
func TestAnEditInPlaceIsWritten(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)

	must(t, files.Writer{}.Write(t.Context(), plan, func(content []byte) ([]byte, error) {
		content[0] = 'O'
		return content, nil
	}))

	holds(t, plan, "One\n")
}

func TestAMissingFileIsNotCreated(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-5/1")

	refused := func(t *testing.T, plan string, err error) {
		t.Helper()
		if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), plan) {
			t.Errorf("error %v, want one that names %s", err, plan)
		}
		if _, err := os.Lstat(plan); !errors.Is(err, fs.ErrNotExist) {
			t.Error("a file is at the path:", err)
		}
	}

	// Deleted after the command read it.
	dir, plan := folderWith(t)
	must(t, os.Remove(plan))
	refused(t, plan, files.Writer{}.Write(t.Context(), plan, adds("two")))
	holdsOnly(t, dir)

	// Deleted while the write was making its change.
	dir, plan = folderWith(t)
	refused(t, plan, files.Writer{}.Write(t.Context(), plan, func(content []byte) ([]byte, error) {
		must(t, os.Remove(plan))
		return append(content, "two\n"...), nil
	}))
	holdsOnly(t, dir)

	// The whole folder is gone.
	dir, _ = folderWith(t)
	gone := filepath.Join(dir, "no", "plan.md")
	refused(t, gone, files.Writer{}.Write(t.Context(), gone, adds("two")))
}

func TestCreateMakesAMissingFile(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	// The mode of a new file is what the umask leaves of 0666.
	reference := filepath.Join(dir, "reference")
	f, err := os.OpenFile(reference, os.O_CREATE|os.O_WRONLY, 0o666)
	must(t, err)
	must(t, f.Close())

	made := filepath.Join(dir, "new.md")
	must(t, files.Writer{}.Create(t.Context(), made, func(content []byte) ([]byte, error) {
		if content != nil {
			t.Errorf("a missing file gave %q", content)
		}
		return []byte("new\n"), nil
	}))
	holds(t, made, "new\n")
	if got, want := statOf(t, made).Mode(), statOf(t, reference).Mode(); got != want {
		t.Errorf("mode %v, want %v", got, want)
	}

	// An existing file, even an empty one, is not nil.
	put(t, plan, "")
	must(t, files.Writer{}.Create(t.Context(), plan, func(content []byte) ([]byte, error) {
		if content == nil {
			t.Error("an empty file gave nil")
		}
		return []byte("two\n"), nil
	}))
	holds(t, plan, "two\n")

	holdsOnly(t, dir, "new.md", "plan.md", "reference")

	err = files.Writer{}.Create(t.Context(), filepath.Join(dir, "no", "x"), adds("x"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("in a missing folder: %v", err)
	}
}

// A file made by another program after a create found none is not overwritten
// with content that ignores it. An empty one has no bytes that differ from
// those of a missing one.
func TestCreateSeesAFileMadeMeanwhile(t *testing.T) {
	t.Parallel()

	for _, theirs := range []string{"theirs\n", ""} {
		dir, _ := folderWith(t)
		made := filepath.Join(dir, "new.md")
		var found []bool

		must(t, files.Writer{}.Create(t.Context(), made, func(content []byte) ([]byte, error) {
			found = append(found, content != nil)
			if content == nil {
				put(t, made, theirs)
			}
			return append(content, "ours\n"...), nil
		}))

		holds(t, made, theirs+"ours\n")
		if !slices.Equal(found, []bool{false, true}) {
			t.Errorf("the change found a file: %v", found)
		}
	}
}

func TestALinkThatLeadsNowhereIsRefused(t *testing.T) {
	t.Parallel()
	dir, _ := folderWith(t)
	link := filepath.Join(dir, "link.md")
	must(t, os.Symlink("absent.md", link))

	for name, write := range map[string]func(context.Context, string, files.ChangeFunc) error{
		"write": files.Writer{}.Write, "create": files.Writer{}.Create,
	} {
		err := write(t.Context(), link, adds("two"))
		if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), link) {
			t.Errorf("%s: %v", name, err)
		}
	}
	holdsOnly(t, dir, "link.md", "plan.md")
	if statOf(t, link).Mode()&fs.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
}

func TestFilesThatAreNotReplaced(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/6")

	for name, c := range map[string]struct {
		// make turns the plan into the case, and returns the path to write.
		make func(t *testing.T, dir, plan string) string
		says string
	}{
		"read-only": {
			make: func(t *testing.T, _, plan string) string {
				must(t, os.Chmod(plan, 0o444))
				return plan
			},
			says: "marked read-only",
		},
		"not writable by its owner": {
			make: func(t *testing.T, _, plan string) string {
				if os.Getuid() == 0 {
					t.Skip("root can write it")
				}
				must(t, os.Chmod(plan, 0o466))
				return plan
			},
			says: "cannot be written",
		},
		"two hard links": {
			make: func(t *testing.T, dir, plan string) string {
				must(t, os.Link(plan, filepath.Join(dir, "also.md")))
				return plan
			},
			says: "hard links",
		},
		"a folder": {
			make: func(t *testing.T, dir, _ string) string {
				sub := filepath.Join(dir, "sub")
				must(t, os.Mkdir(sub, 0o700))
				return sub
			},
			says: "not a regular file",
		},
		// An open of it would block until another process writes.
		"a FIFO": {
			make: func(t *testing.T, dir, _ string) string {
				fifo := filepath.Join(dir, "fifo")
				must(t, syscall.Mkfifo(fifo, 0o600))
				return fifo
			},
			says: "not a regular file",
		},
		"the name of a temporary file": {
			make: func(t *testing.T, dir, _ string) string {
				temporary := filepath.Join(dir, ".plan.md.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp")
				put(t, temporary, "one\n")
				return temporary
			},
			says: "temporary files",
		},
		"a relative path": {
			make: func(*testing.T, string, string) string { return "plan.md" },
			says: "absolute",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, plan := folderWith(t)
			path := c.make(t, dir, plan)
			before, err := os.ReadDir(dir)
			must(t, err)

			for op, write := range map[string]func(context.Context, string, files.ChangeFunc) error{
				"write": files.Writer{}.Write, "create": files.Writer{}.Create,
			} {
				err := write(t.Context(), path, adds("two"))
				if err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), path) {
					t.Errorf("%s: error %v", op, err)
				}
			}
			holds(t, plan, "one\n")
			after, err := os.ReadDir(dir)
			must(t, err)
			if len(after) != len(before) {
				t.Errorf("the folder held %d entries and holds %d", len(before), len(after))
			}
		})
	}
}

func TestAFailureBeforeTheRenameLeavesNothing(t *testing.T) {
	t.Parallel()
	full := errors.New("no space left")

	for name, c := range map[string]struct {
		writer func(t *testing.T, dir string) files.Writer
		says   string
	}{
		"the temporary file cannot be made": {
			writer: func(t *testing.T, dir string) files.Writer {
				if os.Getuid() == 0 {
					t.Skip("root can write in any folder")
				}
				must(t, os.Chmod(dir, 0o500))
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
				return files.Writer{}
			},
			says: "creating the temporary file",
		},
		"the flush of the file fails": {
			writer: func(*testing.T, string) files.Writer {
				return files.Writer{Sync: func(*os.File) error { return full }}
			},
			says: "flushing the temporary file",
		},
		"the rename fails": {
			writer: func(t *testing.T, dir string) files.Writer {
				return files.Writer{
					Hook: func(s files.Step) {
						if s != files.StepWritten {
							return
						}
						made, err := filepath.Glob(filepath.Join(dir, files.TemporaryGlob))
						must(t, err)
						if len(made) != 1 {
							t.Fatalf("temporary files %q", made)
						}
						must(t, os.Remove(made[0]))
					},
				}
			},
			says: "rename",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, plan := folderWith(t)

			err := c.writer(t, dir).Write(t.Context(), plan, adds("two"))

			var unflushed *files.UnflushedError
			if err == nil || errors.As(err, &unflushed) || !strings.Contains(err.Error(), c.says) ||
				!strings.Contains(err.Error(), "nothing was written") || !strings.Contains(err.Error(), plan) {
				t.Errorf("error %v", err)
			}
			holds(t, plan, "one\n")
			holdsOnly(t, dir, "plan.md")
		})
	}
}

func TestAFailedFlushOfTheFolderSaysTheFileChanged(t *testing.T) {
	t.Parallel()
	dir, plan := folderWith(t)
	broken := errors.New("input/output error")
	w := files.Writer{
		Sync: func(f *os.File) error {
			if info, err := f.Stat(); err != nil || info.IsDir() {
				return broken
			}
			return f.Sync()
		},
	}

	err := w.Write(t.Context(), plan, adds("two"))

	var unflushed *files.UnflushedError
	if !errors.As(err, &unflushed) || unflushed.Path != plan || !errors.Is(err, broken) {
		t.Errorf("error %v", err)
	}
	if err != nil && (!strings.Contains(err.Error(), "the file was changed") || strings.Contains(err.Error(), "nothing")) {
		t.Errorf("error %v", err)
	}
	holds(t, plan, "one\ntwo\n")
	holdsOnly(t, dir, "plan.md")
}

func TestTheNextWriteRemovesLeftovers(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-7/2")
	dir, plan := folderWith(t)
	other, _ := folderWith(t)
	// Another file's leftover goes too. What only looks like one stays.
	for _, name := range []string{".plan.md.ratchet-FFFFFFFFFFFFFFFFFFFFFFFFFF.tmp", ".other.md.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", "plan.md.tmp", ".plan.md.tmp"} {
		put(t, filepath.Join(dir, name), "half")
	}
	must(t, os.Mkdir(filepath.Join(dir, ".dir.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp"), 0o700))
	must(t, os.Symlink("plan.md", filepath.Join(dir, ".link.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp")))
	elsewhere := filepath.Join(other, ".plan.md.ratchet-FFFFFFFFFFFFFFFFFFFFFFFFFF.tmp")
	put(t, elsewhere, "half")

	must(t, files.Writer{}.Write(t.Context(), plan, adds("two")))

	holds(t, plan, "one\ntwo\n")
	holdsOnly(t, dir, ".dir.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", ".link.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", ".plan.md.tmp", "plan.md", "plan.md.tmp")
	holds(t, elsewhere, "half")
}
