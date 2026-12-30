package gitfake_test

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/noonat/ratchet/internal/git"
)

// contract is the cases that real git and the fake both run.
var contract = []struct {
	name string
	run  func(w *world)
}{
	{
		name: "root",
		run: func(w *world) {
			w.committed("repo", "dir/a", "1")
			w.mkdir("plain/below")
			w.repo.outside(w.path("plain"))
			w.link(w.path("repo/dir"), "by-link")
			w.root("repo")
			w.root("repo/dir")
			w.root("by-link")
			w.root("repo/dir/a")
			w.root("repo/absent")
			w.root("plain/below")
			w.fingerprint("plain", git.FingerprintOptions{})
			w.head("plain")
			w.tracked("plain", "a")
			w.fingerprint("repo/dir", git.FingerprintOptions{})
			w.fingerprint("by-link", git.FingerprintOptions{})
			w.head("repo")
		},
	},
	{
		name: "no commit",
		run: func(w *world) {
			root := w.init("repo", "a", "1")
			w.head("repo")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.commit("repo", "m", "a")
			w.tracked("repo", "a")
			w.repo.stage(root, "a")
			w.tracked("repo", "a")
			w.repo.commitAll(root)
			head := w.head("repo")
			w.file("repo", head.Tree, "a")
			w.file("repo", head.Commit, "a")
		},
	},
	{
		name: "fingerprint",
		run: func(w *world) {
			root := w.init("repo", "a", "1", "kept", "1", "plan.md", "1", ".a.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", "1")
			w.repo.commitAll(root)
			w.repo.ignore(root, "kept", "skipped", "logs/")
			head := w.head("repo")
			clean := func() { w.fingerprint("repo", git.FingerprintOptions{Plan: w.path("repo/plan.md")}) }
			clean()
			w.fingerprint("repo", git.FingerprintOptions{})
			w.say("head tree", head.Tree)
			w.write("repo/a", "2")
			clean()
			w.write("repo/a", "1")
			clean()
			w.write("repo/skipped", "1")
			w.write("repo/logs/one", "1")
			w.write("repo/.b.ratchet-BBBBBBBBBBBBBBBBBBBBBBBBBB.tmp", "1")
			w.write("repo/.a.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", "2")
			w.mkdir("repo/empty")
			w.write("repo/plan.md", "2")
			clean()
			w.fingerprint("repo", git.FingerprintOptions{})
			w.link(root, "by-link")
			w.fingerprint("repo", git.FingerprintOptions{Plan: w.path("by-link/plan.md")})
			w.fingerprint("repo", git.FingerprintOptions{Plan: w.path("elsewhere/plan.md")})
			w.write("repo/kept", "2")
			clean()
			w.write("repo/kept", "1")
			w.write("repo/logs-file", "1")
			clean()
			w.remove("repo/logs-file")
			w.check(os.Chmod(w.path("repo/a"), 0o700))
			clean()
			w.check(os.Chmod(w.path("repo/a"), 0o600))
			w.link("a", "repo/to-a")
			clean()
			w.remove("repo/to-a")
			w.remove("repo/a")
			clean()
			w.tracked("repo", "a", "kept", "skipped", ".b.ratchet-BBBBBBBBBBBBBBBBBBBBBBBBBB.tmp")
		},
	},
	{
		name: "changed paths",
		run: func(w *world) {
			w.committed("repo", "a", "1", "a.b", "1", "kept", "1", "moved", "same", "swap", "1", "turned", "1")
			before := w.fingerprint("repo", git.FingerprintOptions{})
			w.changes("repo", before, before)
			w.remove("repo/a")
			w.write("repo/a/x", "1")
			w.write("repo/a.b", "2")
			w.write("repo/Z", "1")
			w.remove("repo/moved")
			w.write("repo/to", "same")
			w.remove("repo/swap")
			w.link("kept", "repo/swap")
			w.check(os.Chmod(w.path("repo/turned"), 0o700))
			after := w.fingerprint("repo", git.FingerprintOptions{})
			w.changes("repo", before, after)
			w.changes("repo", after, before)
			w.changes("repo", w.head("repo").Commit, after)
			w.changes("repo", before, strings.Repeat("1", 40))
			w.changes("repo", strings.Repeat("1", 40), after)
			w.changes("repo", before, "HEAD")
			w.changes("repo", "-p", after)
		},
	},
	{
		name: "file",
		run: func(w *world) {
			w.committed("repo", "a", "one\r\n", "dir/b", "", "dir/c d", "3")
			w.link("dir/b", "repo/to-b")
			tree := w.fingerprint("repo", git.FingerprintOptions{})
			for _, p := range []string{
				"a",
				"dir/b",
				"dir/c d",
				"to-b",
				"dir",
				"dir/",
				"a/",
				"a/b",
				"absent",
				"",
				".",
				"..",
				"../a",
				"/a",
				"dir/../a",
				"a\x00",
			} {
				w.file("repo", tree, p)
			}
			w.file("repo", strings.Repeat("1", 40), "a")
			w.file("repo", "main", "a")
			w.write("repo/a", "later")
			w.file("repo", tree, "a")
		},
	},
	{
		name: "tracked and ignored",
		run: func(w *world) {
			root := w.init("repo", "a", "1", "dir/b", "1", "kept/c", "1")
			w.repo.commitAll(root)
			w.repo.ignore(root, "kept/", "out", "logs/", "dir/no")
			w.write("repo/new", "1")
			w.write("repo/kept/d", "1")
			w.tracked("repo", "a", "dir", "dir/", "dir/b", "new", "absent", "kept/c", "kept/d", "../a", "")
			w.ignored(
				"repo",
				"a",
				"new",
				"kept/c",
				"kept/d",
				"kept",
				"kept/",
				"out",
				"out/in",
				"logs",
				"logs/",
				"logs/x",
				"dir/no",
				"dir/b",
				"../a",
				"",
			)
			w.write("repo/logs", "1")
			w.ignored("repo", "logs")
			w.remove("repo/logs")
			w.mkdir("repo/logs")
			w.ignored("repo", "logs")
			w.repo.stage(root, "new")
			w.tracked("repo", "new")
			// A tracked file in an ignored folder is in the tree as it is.
			before := w.fingerprint("repo", git.FingerprintOptions{})
			w.write("repo/kept/c", "2")
			w.changes("repo", before, w.fingerprint("repo", git.FingerprintOptions{}))
			w.repo.untrack(root, "a", "kept/c")
			w.tracked("repo", "a")
			w.ignored("repo", "a", "kept/c")
		},
	},
	{
		name: "commit",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "b", "1", "gone", "1", "unstaged", "1", "out", "1", "kept", "1")
			w.repo.ignore(root, "skipped")
			before := w.head("repo")
			w.write("repo/a", "2")
			w.write("repo/b", "2")
			w.write("repo/dir/new", "1")
			w.write("repo/staged", "1")
			w.write("repo/untracked", "1")
			w.repo.stage(root, "staged", "b")
			w.remove("repo/gone")
			w.remove("repo/unstaged")
			w.repo.stage(root, "unstaged")
			w.repo.untrack(root, "out")
			made := w.commit("repo", "subject\n\nbody", "a", "dir/new", "gone", "unstaged")
			after := w.head("repo")
			w.say("made is head", made, after.Commit)
			w.changes("repo", before.Tree, after.Tree)
			w.file("repo", after.Tree, "a")
			w.tracked("repo", "a", "b", "dir/new", "gone", "unstaged", "out", "staged", "untracked")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.commit("repo", "rest", "b", "staged", "untracked", "out")
			w.changes("repo", after.Tree, w.head("repo").Tree)

			w.write("repo/skipped", "1")
			w.write("repo/fresh", "1")
			w.commit("repo", "m", "skipped")
			w.commit("repo", "m", "absent")
			w.commit("repo", "m", "kept")
			w.commit("repo", " \n\t", "fresh")
			w.commit("repo", "", "fresh")
			w.commit("repo", "m")
			w.commit("repo", "m", "../a")
			w.commit("repo", "m", "dir")
			w.commit("repo", "m", "dir/")
			w.write("repo/more/x", "1")
			w.commit("repo", "m", "more")
			w.remove("repo/dir")
			w.commit("repo", "m", "dir")
			w.commit("repo", "m", "fresh", "absent")
			w.tracked("repo", "fresh", "more/x", "skipped", "kept")
			w.head("repo")
		},
	},
	{
		name: "commit folders and swaps",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "dir/x", "1", "kept", "1")
			w.head("repo")
			commit := func(paths ...string) {
				w.repo.refuseCommit(root)
				w.commit("repo", "m", paths...)
				w.tracked("repo", "a", "a/y", "dir", "dir/x", "new/x")
				before := w.head("repo")
				w.commit("repo", "m", paths...)
				w.changes("repo", before.Tree, w.head("repo").Tree)
				w.tracked("repo", "a", "a/y", "dir", "dir/x", "new/x")
			}
			w.write("repo/new/x", "1")
			w.write("repo/dir/x", "2")
			commit("new", "dir/")
			w.remove("repo/dir")
			w.write("repo/dir", "1")
			commit("dir", "dir/x")
			w.remove("repo/a")
			w.write("repo/a/y", "1")
			commit("a", "a/y")
			w.remove("repo/a")
			commit("a")
			// Only the new side of a swap is named, and the old one goes with it.
			w.write("repo/kept2/x", "1")
			commit("kept2")
			w.remove("repo/kept")
			w.write("repo/kept/y", "1")
			commit("kept/y")
			w.remove("repo/kept2")
			w.write("repo/kept2", "1")
			commit("kept2")
		},
	},
	{
		name: "the index after a commit",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "b", "1")
			w.head("repo")
			// A file makes way for a folder, and only what is in it is named.
			w.remove("repo/a")
			w.write("repo/a/y", "1")
			w.commit("repo", "m1", "a/y")
			w.tracked("repo", "a", "a/y")
			// A commit that was not made leaves a removal unrecorded, and the entry of
			// a new file in place.
			w.remove("repo/b")
			w.write("repo/n", "1")
			w.repo.loseCommit(root, false)
			w.commit("repo", "m2", "b", "n")
			w.repo.restore(root)
			w.tracked("repo", "b", "n")
			w.head("repo")
			for _, message := range []string{
				"with\x00nul", "Signed-off-by: A <a@example.invalid>\n", "\n\nSigned-off-by: A <a@example.invalid>",
			} {
				w.commit("repo", message, "n")
			}
			w.tracked("repo", "n")
			w.head("repo")
			w.commit("repo", "subject\n\nSigned-off-by: A <a@example.invalid>", "n")
			w.head("repo")
		},
	},
	{
		name: "a slash after a file",
		run: func(w *world) {
			w.committed("repo", "a", "1", "dir/x", "1")
			tree := w.head("repo").Tree
			w.write("repo/a", "2")
			w.write("repo/new", "1")
			w.commit("repo", "m1", "a/")
			w.commit("repo", "m2", "new/")
			w.commit("repo", "m3", "dir/x/")
			w.file("repo", tree, "a/")
			w.tracked("repo", "a/", "dir/")
			w.ignored("repo", "a/", "new/")
			w.head("repo")
		},
	},
	{
		name: "a slash after a file that stands where HEAD has a folder",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "d/x", "1", "e/x", "1", "f/x", "1", "g/x", "1", "h", "1")
			w.head("repo")
			// The folder's file is still in the index, or out of it.
			w.remove("repo/e")
			w.write("repo/e", "2")
			w.commit("repo", "m1", "e/")
			w.tracked("repo", "e", "e/x")
			w.remove("repo/d")
			w.write("repo/d", "2")
			w.repo.untrack(root, "d/x")
			w.commit("repo", "m2", "d/")
			w.tracked("repo", "d", "d/x")
			w.remove("repo/f")
			w.write("repo/f", "2")
			w.repo.untrack(root, "f/x")
			w.write("repo/a", "2")
			w.commit("repo", "m3", "a", "f/")
			w.commit("repo", "m4", "f")
			w.tracked("repo", "f", "f/x")
			// Nothing is at the folder's name, and the index has lost its file.
			w.remove("repo/g")
			w.repo.untrack(root, "g/x")
			w.commit("repo", "m5", "g/")
			// The same for a file.
			w.remove("repo/h")
			w.repo.untrack(root, "h")
			w.commit("repo", "m6", "h")
			w.head("repo")
		},
	},
	{
		name: "what stays as it was",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "b", "1")
			// Adding a file under an unmerged one leaves its sides.
			w.repo.unmerge(root, "a")
			w.remove("repo/a")
			w.write("repo/a/y", "1")
			w.repo.stage(root, "a/y")
			w.tracked("repo", "a", "a/y")
			w.fingerprint("repo", git.FingerprintOptions{})
			// What is to happen after a commit waits for one.
			w.repo.commitAll(root)
			w.repo.loseCommit(root, true)
			w.commit("repo", "nothing", "b")
			w.write("repo/b", "2")
			w.commit("repo", "m1", "b")
			w.repo.restore(root)
			w.repo.warnCommit(root)
			w.commit("repo", "nothing", "b")
			w.write("repo/b", "3")
			w.commit("repo", "m2", "b")
			w.head("repo")
		},
	},
	{
		name: "intent to add left by a lost commit",
		run: func(w *world) {
			root := w.committed("repo", "a", "1")
			w.head("repo")
			lose := func(message, path string) {
				w.repo.loseCommit(root, false)
				w.commit("repo", message, path)
				w.repo.restore(root)
			}
			// The entry is of a file, and a folder is to take its place.
			w.write("repo/n", "1")
			lose("m1", "n")
			w.remove("repo/n")
			w.commit("repo", "gone", "n")
			w.write("repo/n/new", "1")
			w.commit("repo", "m2", "n/new")
			w.commit("repo", "m3", "n")
			w.tracked("repo", "n", "n/new")
			// The entry is under a folder, and a file is to take its place. The
			// outcome that is armed waits for a commit that gets further.
			w.write("repo/m/x", "1")
			lose("m4", "m/x")
			w.remove("repo/m")
			w.write("repo/m", "1")
			w.repo.refuseCommit(root)
			w.commit("repo", "m5", "m")
			w.tracked("repo", "m", "m/x")
			w.write("repo/a", "2")
			w.commit("repo", "m6", "a")
			w.head("repo")
			// With the file's content added, a folder takes its place as any other's.
			w.repo.restore(root)
			w.write("repo/k", "1")
			lose("m7", "k")
			w.repo.stage(root, "k")
			w.remove("repo/k")
			w.write("repo/k/new", "1")
			w.commit("repo", "m8", "k/new")
			w.tracked("repo", "k", "k/new")
			// The same once a commit has taken the file.
			w.write("repo/j", "1")
			lose("m9", "j")
			w.commit("repo", "m10", "j")
			w.remove("repo/j")
			w.write("repo/j/new", "1")
			w.commit("repo", "m11", "j/new")
			w.tracked("repo", "j", "j/new")
			w.head("repo")
		},
	},
	{
		name: "a slash after a file that took a folder's place",
		run: func(w *world) {
			// The file is staged or not, the commit is of the folder or of its file,
			// and its outcome is read or not.
			for i, c := range []struct {
				path  string
				stage bool
				lose  bool
			}{
				{
					path:  "d/",
					stage: true,
					lose:  false,
				},
				{
					path:  "d/x",
					stage: true,
					lose:  false,
				},
				{
					path:  "d/",
					stage: false,
					lose:  false,
				},
				{
					path:  "d/x",
					stage: false,
					lose:  false,
				},
				{
					path:  "d/",
					stage: true,
					lose:  true,
				},
				{
					path:  "d/",
					stage: false,
					lose:  true,
				},
				{
					path:  "d/x",
					stage: false,
					lose:  true,
				},
				{
					path:  "d",
					stage: false,
					lose:  true,
				},
			} {
				name := fmt.Sprintf("repo%d", i)
				// Each repository has its own content, so that no two commits of real
				// git, made in the same second, are one.
				root := w.committed(name, "a", name, "d/x", "1")
				w.head(name)
				w.remove(name + "/d")
				w.write(name+"/d", "2")
				if c.stage {
					w.repo.stage(root, "d")
				}
				if c.lose {
					w.repo.loseCommit(root, false)
				}
				w.commit(name, "m", c.path)
				w.repo.restore(root)
				w.head(name)
				w.tracked(name, "d", "d/x")
			}
		},
	},
	{
		name: "setup with folders",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "dir/x", "1", "dir/y", "1")
			all := []string{"a", "a/y", "dir/x", "dir/y", "dir/z"}
			w.repo.untrack(root, "dir")
			w.tracked("repo", all...)
			w.write("repo/dir/z", "1")
			w.remove("repo/dir/y")
			w.repo.stage(root, "dir/")
			w.tracked("repo", all...)
			w.remove("repo/a")
			w.write("repo/a/y", "1")
			w.repo.stage(root, "a")
			w.tracked("repo", all...)
			w.remove("repo/dir")
			w.repo.stage(root, "dir")
			w.tracked("repo", all...)
		},
	},
	{
		name: "a temporary file that cannot be read",
		run: func(w *world) {
			w.committed("repo", "a", "1")
			before := w.fingerprint("repo", git.FingerprintOptions{})
			w.write("repo/.a.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", "1")
			w.check(os.Chmod(w.path("repo/.a.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp"), 0))
			w.changes("repo", before, w.fingerprint("repo", git.FingerprintOptions{}))
		},
	},
	{
		name: "submodule not checked out",
		run: func(w *world) {
			root := w.committed("repo", "a", "1")
			middle := w.committed("repo/middle", "m", "1")
			inner := w.committed("repo/middle/sub", "s", "1")
			w.repo.commitAll(middle)
			w.repo.commitAll(root)
			head := w.head("repo")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.repo.uncheckout(inner)
			w.fingerprint("repo", git.FingerprintOptions{})
			without := w.fingerprint("repo/middle", git.FingerprintOptions{})
			w.changes("repo/middle", w.head("repo/middle").Tree, without)
			// A commit of all that is on disk keeps the entry of the emptied one.
			w.repo.commitAll(middle)
			w.tracked("repo/middle", "sub")
			w.head("repo/middle")
			w.repo.uncheckout(middle)
			w.changes("repo", head.Tree, w.fingerprint("repo", git.FingerprintOptions{}))
			w.tracked("repo", "middle")
		},
	},
	{
		name: "commit outcomes",
		run: func(w *world) {
			root := w.committed("repo", "a", "1")
			w.head("repo")
			w.write("repo/a", "2")
			w.write("repo/new", "1")
			w.repo.refuseCommit(root)
			w.commit("repo", "m", "a", "new")
			w.head("repo")
			w.tracked("repo", "new")
			w.commit("repo", "m", "a", "new")
			w.head("repo")

			w.write("repo/a", "3")
			w.repo.warnCommit(root)
			w.commit("repo", "m", "a")
			w.head("repo")

			w.write("repo/a", "4")
			w.repo.loseCommit(root, true)
			w.commit("repo", "m", "a")
			w.repo.restore(root)
			w.file("repo", w.head("repo").Tree, "a")

			w.write("repo/a", "5")
			w.repo.loseCommit(root, false)
			w.commit("repo", "m", "a")
			w.repo.restore(root)
			w.file("repo", w.head("repo").Tree, "a")
		},
	},
	{
		name: "inner repository",
		run: func(w *world) {
			root := w.committed("repo", "a", "1")
			inner := w.committed("repo/sub", "in", "1")
			w.root("repo/sub")
			first := w.fingerprint("repo", git.FingerprintOptions{})
			w.changes("repo", w.head("repo").Tree, first)
			w.file("repo", first, "sub")
			w.file("repo", first, "sub/in")
			w.tracked("repo", "sub")
			w.commit("repo", "add", "sub")
			w.repo.stage(root, "sub")
			w.commit("repo", "add", "sub")
			w.tracked("repo", "sub", "sub/in")
			w.write("repo/sub/.in.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp", "1")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.write("repo/sub/in", "2")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.write("repo/sub/in", "1")
			w.write("repo/sub/untracked", "1")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.remove("repo/sub/untracked")
			w.repo.unmerge(inner, "in")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.repo.stage(inner, "in")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.remove("repo/sub/.in.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp")
			w.write("repo/sub/in", "3")
			w.repo.commitAll(inner)
			moved := w.fingerprint("repo", git.FingerprintOptions{})
			w.changes("repo", first, moved)
			w.commit("repo", "move", "sub")
			w.fingerprint("repo", git.FingerprintOptions{})

			w.committed("repo/sub/deeper", "d", "1")
			w.repo.commitAll(inner)
			w.repo.commitAll(root)
			w.fingerprint("repo", git.FingerprintOptions{})
			w.write("repo/sub/deeper/d", "2")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.remove("repo/sub")
			w.changes("repo", w.head("repo").Tree, w.fingerprint("repo", git.FingerprintOptions{}))
		},
	},
	{
		name: "unmerged",
		run: func(w *world) {
			root := w.committed("repo", "a", "1", "b", "1")
			w.head("repo")
			w.repo.unmerge(root, "b")
			w.repo.unmerge(root, "a")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.tracked("repo", "a")
			w.write("repo/a", "2")
			w.commit("repo", "m", "a")
			w.head("repo")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.repo.stage(root, "a", "b")
			w.fingerprint("repo", git.FingerprintOptions{})
		},
	},
	{
		name: "work tree",
		run: func(w *world) {
			w.committed("repo", "a", "1", "dir/b", "1")
			w.committed("repo/sub", "in", "1")
			w.write("repo/a", "2")
			w.write("repo/c", "1")
			w.link("a", "repo/to-a")
			w.check(os.Chmod(w.path("repo/c"), 0o700))
			tree := w.fingerprint("repo", git.FingerprintOptions{})
			main := w.head("repo")
			w.add("repo", "deep/linked", tree)
			w.listing("deep/linked")
			w.root("deep/linked/dir")
			w.head("deep/linked")
			w.fingerprint("deep/linked", git.FingerprintOptions{})
			w.linked("deep/linked")
			w.linked("repo")
			// The folder of a repository inside is empty in a new work tree, and a
			// file in it would not be in any tree.
			w.write("deep/linked/sub/x", "1")
			w.fingerprint("deep/linked", git.FingerprintOptions{})
			w.remove("deep/linked/sub/x")

			w.write("deep/linked/a", "3")
			w.tracked("deep/linked", "c", "a")
			made := w.commit("deep/linked", "m", "a")
			w.head("repo")
			w.file("repo", made, "a")
			w.fingerprint("repo", git.FingerprintOptions{})

			w.add("repo", "deep/linked", tree)
			w.write("full/x", "1")
			w.add("repo", "full", tree)
			w.listing("full")
			w.add("repo", "unknown", strings.Repeat("1", 40))
			w.listing("unknown")
			w.add("repo", "./relative", tree)
			w.add("repo", "bad", "HEAD")
			w.mkdir("empty")
			w.add("repo", "empty", main.Commit)
			w.listing("empty")
			w.drop("repo", "full")
			w.drop("repo", "repo")
			w.drop("repo", "./relative")
			w.write("deep/linked/untracked", "1")
			w.drop("repo", "deep/linked")
			w.listing("deep/linked")
			w.root("deep/linked")
			w.drop("repo", "deep/linked")
			w.remove("empty")
			w.drop("repo", "empty")
			w.listing("repo")
		},
	},
	{
		name: "canceled",
		run: func(w *world) {
			w.committed("repo", "a", "1")
			tree := w.head("repo").Tree
			w.write("repo/a", "2")
			ctx, cancel := context.WithCancel(w.ctx)
			cancel()
			w.ctx = ctx
			w.root("repo")
			w.head("repo")
			w.fingerprint("repo", git.FingerprintOptions{})
			w.changes("repo", tree, tree)
			w.file("repo", tree, "a")
			w.commit("repo", "m", "a")
			w.tracked("repo", "a")
			w.ignored("repo", "a")
			w.linked("repo")
			w.add("repo", "linked", tree)
			w.drop("repo", "linked")
			w.ctx = w.t.Context()
			w.head("repo")
			w.listing("linked")
		},
	},
}
