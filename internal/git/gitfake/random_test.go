package gitfake_test

import (
	"flag"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
)

// long is how long to go on comparing with sequences of new seeds, as in
// go test ./internal/git/gitfake -run Random -random 60s.
var long = flag.Duration("random", 0, "compare random sequences for this long")

// from is the seed that the long comparison starts at, so that several can run
// side by side.
var from = flag.Uint64("from", 100, "the first seed that -random compares")

// The names that the sequences use. A file and a folder can take each other's
// place at "a" and at "d", "in" is a repository inside, "skip" is ignored, and
// "kept" is ignored but tracked until a sequence takes it out of the index.
//
// The sequences leave out symbolic links, file modes, further ignore rules,
// canceled calls, a path outside every repository and the refusal of relative or
// taken work tree paths, which the fixed cases cover.
var (
	randomFiles = []string{"a", "a/y", "b", "d", "d/x", "skip", "kept", ".b.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp"}
	randomPaths = []string{"a", "a/y", "a/", "b", "d", "d/x", "d/", "skip", "kept", "in"}
)

const randomSteps = 14

// step does one thing to a world, the same thing whichever it is. It chooses
// from the random source and from what is on disk and tracked, which are the
// same in two worlds that have answered alike.
type step struct {
	w    *world
	rng  *rand.Rand
	log  []string
	made int
	// tree is the work tree that the step works in, "repo" or "linked".
	tree string
	// linked says that there is a linked work tree.
	linked bool
	// emptied says that the repository inside is no longer checked out.
	emptied bool
}

func (s *step) pick(from []string) string { return from[s.rng.IntN(len(from))] }

func (s *step) note(format string, args ...any) {
	s.log = append(s.log, fmt.Sprintf(format, args...))
}

func (s *step) onDisk(p string) (fs.FileInfo, bool) {
	info, err := os.Lstat(s.w.path(s.tree + "/" + p))
	return info, err == nil
}

// tracked returns the names that the index holds at or under p.
func (s *step) tracked(p string) []string {
	var found []string
	for _, name := range randomFiles {
		if name == p || strings.HasPrefix(name, p+"/") {
			if ok, err := s.w.git.Tracked(s.w.ctx, s.w.path(s.tree), name); err == nil && ok {
				found = append(found, name)
			}
		}
	}
	return found
}

// write makes the file, in place of what is in its way.
func (s *step) write(p, content string) {
	s.w.t.Helper()
	for folder := path.Dir(p); folder != "."; folder = path.Dir(folder) {
		if info, ok := s.onDisk(folder); ok && !info.IsDir() {
			s.w.remove(s.tree + "/" + folder)
		}
	}
	if info, ok := s.onDisk(p); ok && info.IsDir() {
		s.w.remove(s.tree + "/" + p)
	}
	s.w.write(s.tree+"/"+p, content)
}

// remove deletes the path and the folders that it leaves empty.
func (s *step) remove(p string) {
	s.w.remove(s.tree + "/" + p)
	for folder := path.Dir(p); folder != "."; folder = path.Dir(folder) {
		if os.Remove(s.w.path(s.tree+"/"+folder)) != nil {
			return
		}
	}
}

func (s *step) stage(root, p string) {
	name := strings.TrimSuffix(p, "/")
	info, ok := s.onDisk(name)
	// Git refuses a slash after a file, and a path that holds nothing for it, as
	// an ignored file that is not tracked does.
	if ok && !info.IsDir() && name != p {
		return
	}
	there := ok && name != "skip" && name != "kept" && (!info.IsDir() || holdsFiles(s.w.path(s.tree+"/"+name)))
	held := s.tracked(name)
	if name != p {
		held = slices.DeleteFunc(held, func(q string) bool { return q == name })
	}
	if !there && len(held) == 0 {
		return
	}
	s.note("stage %s", p)
	s.w.repo.stage(root, p)
}

func holdsFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		found = found || (err == nil && !d.IsDir())
		return nil
	})
	return found
}

func (s *step) commit(root string) {
	var paths []string
	for range 1 + s.rng.IntN(3) {
		if p := s.pick(randomPaths); !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	// The fake does not model a folder that takes an unmerged file's place.
	if s.replacesUnmerged(paths) {
		return
	}
	outcome := s.rng.IntN(20)
	switch {
	case outcome < 2:
		s.note("refuse the next commit")
		s.w.repo.refuseCommit(root)
	case outcome < 4:
		s.note("lose the next commit, made")
		s.w.repo.loseCommit(root, true)
	case outcome < 5:
		s.note("lose the next commit, not made")
		s.w.repo.loseCommit(root, false)
	case outcome < 6:
		s.note("warn of the next commit")
		s.w.repo.warnCommit(root)
	}
	s.made++
	s.note("commit %v", paths)
	s.w.commit(s.tree, fmt.Sprintf("m%d", s.made), paths...)
	s.w.repo.restore(root)
}

// replacesUnmerged reports whether a commit of the paths would put a folder
// where an unmerged file is, or a file where a folder holds one.
func (s *step) replacesUnmerged(paths []string) bool {
	var unmerged *git.UnmergedError
	if _, err := s.w.git.Fingerprint(s.w.ctx, s.w.path(s.tree), git.FingerprintOptions{}); !errors.As(err, &unmerged) {
		return false
	}
	return slices.ContainsFunc(unmerged.Paths, func(name string) bool {
		for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
			if info, ok := s.onDisk(folder); ok && !info.IsDir() && slices.Contains(paths, folder) {
				return true
			}
		}
		return holdsFiles(s.w.path(s.tree+"/"+name)) && slices.ContainsFunc(paths, func(p string) bool {
			p = strings.TrimSuffix(p, "/")
			info, ok := s.onDisk(name)
			return ok && info.IsDir() && (p == name || strings.HasPrefix(p, name+"/"))
		})
	})
}

// workTree adds a linked work tree, removes it or moves between it and the main
// one.
func (s *step) workTree() {
	switch {
	case !s.linked:
		tree := s.w.head("repo").Tree
		if s.rng.IntN(2) == 0 {
			tree = s.w.fingerprint("repo", git.FingerprintOptions{})
		}
		if tree == "" {
			return
		}
		s.note("add a work tree")
		s.w.add("repo", "linked", tree)
		s.linked = true
	case s.rng.IntN(3) == 0:
		s.note("remove the work tree")
		s.w.drop("repo", "linked")
		s.w.listing("linked")
		s.linked, s.tree = false, "repo"
	case s.tree == "repo":
		s.note("work in the linked work tree")
		s.tree = "linked"
	default:
		s.note("work in the main work tree")
		s.tree = "repo"
	}
}

// inner changes the repository inside the main work tree.
func (s *step) inner() {
	if s.emptied {
		return
	}
	root := s.w.path("repo/in")
	switch s.rng.IntN(5) {
	case 0:
		content := s.pick([]string{"1", "2"})
		s.note("write in/f %s", content)
		s.w.write("repo/in/f", content)
	case 1:
		s.note("commit in the repository inside")
		s.w.repo.commitAll(root)
	case 2:
		s.note("write in/new")
		s.w.write("repo/in/new", "1")
	case 3:
		s.note("remove in/new")
		s.w.remove("repo/in/new")
	default:
		// The index has to hold it, or nothing says that a repository is there.
		if ok, err := s.w.git.Tracked(s.w.ctx, s.w.path("repo"), "in"); err == nil && ok {
			s.note("uncheckout in")
			s.w.repo.uncheckout(root)
			s.emptied = true
		}
	}
}

// take does one random thing and records what the world then answers.
func (s *step) take() {
	root := s.w.path(s.tree)
	switch s.rng.IntN(15) {
	case 0, 1, 2:
		p, content := s.pick(randomFiles), s.pick([]string{"1", "2"})
		s.note("write %s %s", p, content)
		s.write(p, content)
	case 3:
		p := s.pick(randomFiles)
		if _, ok := s.onDisk(p); ok {
			s.note("remove %s", p)
			s.remove(p)
		}
	case 4:
		s.stage(root, s.pick(randomPaths))
	case 5:
		p := s.pick(randomPaths)
		name := strings.TrimSuffix(p, "/")
		// A slash after a file matches nothing.
		if held := s.tracked(name); len(held) > 0 && (name == p || !slices.Contains(held, name)) {
			s.note("untrack %s", p)
			s.w.repo.untrack(root, p)
		}
	case 6:
		p := s.pick(randomFiles)
		if slices.Contains(s.tracked(p), p) {
			s.note("unmerge %s", p)
			s.w.repo.unmerge(root, p)
		}
	case 7:
		s.note("commit all")
		s.w.repo.commitAll(root)
	case 8:
		s.workTree()
	case 9:
		s.inner()
	default:
		s.commit(root)
	}
	s.observe()
}

func (s *step) observe() {
	head := s.w.head(s.tree)
	plan := s.w.path(s.tree + "/" + s.pick(randomFiles))
	tree := s.w.fingerprint(s.tree, git.FingerprintOptions{})
	if tree != "" {
		s.w.changes(s.tree, head.Tree, tree)
	}
	s.w.fingerprint(s.tree, git.FingerprintOptions{Plan: plan})
	s.w.linked(s.tree)
	for _, p := range randomFiles {
		s.w.file(s.tree, head.Tree, p)
	}
	s.w.tracked(s.tree, append(slices.Clone(randomFiles), "in")...)
	s.w.ignored(s.tree, randomPaths...)
}

// sequence runs the steps of one seed in the world, and calls check after each.
func sequence(w *world, seed uint64, check func(done int, log []string) bool) {
	w.t.Helper()
	root := w.init("repo", "a", "1", "d/x", "1", "b", "1", "kept", "1")
	w.committed("repo/in", "f", "1")
	w.repo.commitAll(root)
	w.repo.ignore(root, "skip", "kept")
	w.repo.commitAll(root)
	// A seeded source repeats a sequence, which is what it is for here.
	s := &step{w: w, rng: rand.New(rand.NewPCG(seed, seed)), tree: "repo"} //nolint:gosec
	for i := range randomSteps {
		s.take()
		if !check(i, s.log) {
			return
		}
	}
}

// compareSequences runs the seed on the fake and on real git, and reports the
// first step where they answer differently.
func compareSequences(t *testing.T, seed uint64) {
	t.Helper()
	fake, real := fakeWorld(t, t), realWorld(t)
	var answers []int
	var logs [][]string
	sequence(fake, seed, func(_ int, log []string) bool {
		answers = append(answers, len(fake.lines))
		logs = append(logs, slices.Clone(log))
		return true
	})
	from := 0
	sequence(real, seed, func(i int, _ []string) bool {
		to := len(real.lines)
		got, want := fake.lines[from:min(answers[i], len(fake.lines))], real.lines[from:to]
		if answers[i] != to || !slices.Equal(got, want) {
			var differ []string
			for n := range want {
				if n >= len(got) || got[n] != want[n] {
					differ = append(differ, fmt.Sprintf("fake %q, git %q", at(got, n), want[n]))
				}
			}
			t.Errorf("seed %d, after:\n  %s\n%s", seed, strings.Join(logs[i], "\n  "), strings.Join(differ, "\n"))
			return false
		}
		from = to
		return true
	})
}

func at(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return ""
}

func TestRandomSequencesAnswerAlike(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, seed := range []uint64{1, 2, 3} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			compareSequences(t, seed)
		})
	}
	// The failures of a long run are each found again by their seed.
	for seed, end := *from, time.Now().Add(*long); time.Now().Before(end) && !t.Failed(); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { //nolint:paralleltest
			compareSequences(t, seed)
		})
	}
}
