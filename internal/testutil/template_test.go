package testutil_test

import (
	"compress/zlib"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func gitIn(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A repository with a linked work tree holds absolute paths both ways, and a
// copy of the two is a repository of its own.
func TestATemplateIsBuiltOnceAndCopied(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var builds atomic.Int32
	var built string
	template := testutil.NewTemplate(func(t testing.TB, dir string) {
		builds.Add(1)
		built = dir
		repo := filepath.Join(dir, "repo")
		gitIn(t, dir, "init", "-q", "repo")
		if err := os.WriteFile(filepath.Join(repo, "a"), []byte("1"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(repo, "a"), filepath.Join(dir, "to-a")); err != nil {
			t.Fatal(err)
		}
		gitIn(t, repo, "add", "a")
		gitIn(t, repo, "commit", "-q", "-m", "one")
		gitIn(t, repo, "worktree", "add", "-q", "--detach", filepath.Join(dir, "linked"))
	})

	copies := make([]string, 4)
	t.Run("copies", func(t *testing.T) {
		for i := range copies {
			t.Run("copy", func(t *testing.T) {
				t.Parallel()
				dir := template.Copy(t)
				copies[i] = dir
				for folder, want := range map[string]string{"repo": "repo", "linked": "linked"} {
					work := filepath.Join(dir, folder)
					if got := gitIn(t, work, "rev-parse", "--show-toplevel"); got != filepath.Join(dir, want) {
						t.Errorf("%s is the work tree %s", work, got)
					}
					if got := gitIn(t, work, "status", "--porcelain"); got != "" {
						t.Errorf("status of %s: %q", work, got)
					}
				}
				common := gitIn(t, filepath.Join(dir, "linked"), "rev-parse", "--path-format=absolute", "--git-common-dir")
				if common != filepath.Join(dir, "repo", ".git") {
					t.Errorf("the linked work tree belongs to %s", common)
				}
				if target, err := os.Readlink(filepath.Join(dir, "to-a")); target != filepath.Join(dir, "repo", "a") {
					t.Errorf("the link is to %s: %v", target, err)
				}
				info, err := os.Stat(filepath.Join(dir, "repo", "a"))
				if err != nil || info.Mode().Perm() != 0o700 {
					t.Errorf("the mode of a is %v: %v", info.Mode(), err)
				}
				original, err := os.Stat(filepath.Join(built, "repo", "a"))
				if err != nil || !original.ModTime().Equal(info.ModTime()) {
					t.Errorf("the time of a changed: %v", err)
				}
			})
		}
	})
	if builds.Load() != 1 {
		t.Errorf("built %d times", builds.Load())
	}
	for _, dir := range copies[1:] {
		if dir == copies[0] || dir == built {
			t.Errorf("two tests got %s", dir)
		}
	}
}

// failing is a test whose failure is the thing under test.
type failing struct {
	testing.TB
	message string
}

type stopped struct{}

func (f *failing) Fatalf(format string, args ...any) {
	f.message = format + " " + strings.Trim(strings.Repeat("%s ", len(args)), " ")
	for _, a := range args {
		f.message += " " + a.(string)
	}
	panic(stopped{})
}

func (f *failing) Fatal(args ...any) {
	f.message = args[0].(string)
	panic(stopped{})
}

// failure returns what failed the test that copied the template.
func failure(t *testing.T, template *testutil.Template) (message string) {
	t.Helper()
	f := &failing{TB: t}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stopped); !ok {
				panic(r)
			}
		}
		message = f.message
	}()
	template.Copy(f)
	return ""
}

// A path that cannot be rewritten, as one inside a compressed object, fails the
// test that uses the copy.
func TestACopyThatHoldsTheTemplatesPathFails(t *testing.T) {
	t.Parallel()

	var built string
	compressed := testutil.NewTemplate(func(t testing.TB, dir string) {
		built = dir
		f, err := os.Create(filepath.Join(dir, "object"))
		if err != nil {
			t.Fatal(err)
		}
		w := zlib.NewWriter(f)
		_, err = w.Write([]byte("blob\x00url = " + dir + "/origin\n"))
		if err == nil {
			err = w.Close()
		}
		if err == nil {
			err = f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	})
	message := failure(t, compressed)
	if !strings.Contains(message, "still holds the template's path") || !strings.Contains(message, built) ||
		!strings.Contains(message, "object") {
		t.Errorf("failed with %q", message)
	}
}

// git gc moves objects into a pack, where a path that one holds cannot be seen.
func TestATemplateThatHoldsAPackFails(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	packed := testutil.NewTemplate(func(t testing.TB, dir string) {
		gitIn(t, dir, "init", "-q")
		if err := os.WriteFile(filepath.Join(dir, "a"), []byte("url = "+dir+"/origin\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", "a")
		gitIn(t, dir, "commit", "-q", "-m", "one")
		if err := os.Remove(filepath.Join(dir, "a")); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "gc", "-q")
	})
	message := failure(t, packed)
	if !strings.Contains(message, ".pack") || !strings.Contains(message, "git gc") {
		t.Errorf("failed with %q", message)
	}
}

// Copy rewrites the targets of links, so the check of them is asked directly.
func TestALinkThatHoldsTheTemplatesPathIsFound(t *testing.T) {
	t.Parallel()

	dir, built := t.TempDir(), "/nowhere/template"
	link := filepath.Join(dir, "link")
	if err := os.Symlink(built+"/origin", link); err != nil {
		t.Fatal(err)
	}
	if found, err := testutil.Holding(dir, built); found != link || err != nil {
		t.Errorf("found %q: %v", found, err)
	}
}

// A template whose build failed is not copied half made.
func TestATemplateThatFailedToBuild(t *testing.T) {
	t.Parallel()

	template := testutil.NewTemplate(func(t testing.TB, _ string) { t.Fatal("no fixture") })
	if message := failure(t, template); message != "no fixture" {
		t.Errorf("failed with %q", message)
	}
	if message := failure(t, template); !strings.Contains(message, "the test that built the template failed") {
		t.Errorf("failed with %q", message)
	}
}
