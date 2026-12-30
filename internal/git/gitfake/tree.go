package gitfake

import (
	"crypto/sha1"
	"encoding/hex"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
)

// fileMode is the mode of a tree's entry, as git writes it.
type fileMode string

const (
	fileModeRegular    fileMode = "100644"
	fileModeExecutable fileMode = "100755"
	fileModeSymlink    fileMode = "120000"
	fileModeGitlink    fileMode = "160000"
)

// entry is one file of a tree. The data of a link is its target, and of an inner
// repository the commit it has checked out.
type entry struct {
	mode fileMode
	data string
}

// snapshot is the files of a tree by path.
type snapshot map[string]entry

func (s snapshot) paths() []string {
	return slices.Sorted(maps.Keys(s))
}

// id is the same for the same files, as a tree's id is.
func (s snapshot) id() string {
	parts := []string{"tree"}
	for _, p := range s.paths() {
		parts = append(parts, p, string(s[p].mode), s[p].data)
	}
	return hashed(parts...)
}

// hashed returns an id of the length of git's, made from the parts.
func hashed(parts ...string) string {
	h := sha1.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(strconv.Itoa(len(p)) + ":" + p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func itoa(n int) string { return strconv.Itoa(n) }

func indexOf(files snapshot) map[string]string {
	index := map[string]string{}
	for p, e := range files {
		index[p] = ""
		if e.mode == fileModeGitlink {
			index[p] = e.data
		}
	}
	return index
}

// read returns the entry of one file on disk.
func read(file string, info fs.FileInfo) (entry, error) {
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(file)
		return entry{mode: fileModeSymlink, data: target}, errors.Wrap(err, "reading a link")
	}
	content, err := os.ReadFile(file)
	mode := fileModeRegular
	if info.Mode()&0o100 != 0 {
		mode = fileModeExecutable
	}
	return entry{mode: mode, data: string(content)}, errors.Wrap(err, "reading a file")
}

// snapshot reads the files of the work tree that git would add: those in the
// index, and the others that no rule ignores. It also returns the inner
// repositories that have changes of their own. A fingerprint leaves Ratchet's
// temporary files out, and does not read them.
func (f *Fake) snapshot(
	root string, w *worktree, leaveOut bool,
) (held snapshot, changed []string, err error) {
	f.t.Helper()
	held = snapshot{}
	// wanted reports whether a folder holds anything that is in the index.
	wanted := func(dir string) bool {
		for p := range w.index {
			if strings.HasPrefix(p, dir+"/") {
				return true
			}
		}
		return false
	}
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "reading the work tree")
		}
		if file == root {
			return nil
		}
		p, err := filepath.Rel(root, file)
		if err != nil {
			return errors.Wrap(err, "reading the work tree")
		}
		p = filepath.ToSlash(p)
		recorded, tracked := w.index[p]
		switch name := d.Name(); {
		case name == ".git":
			return f.refuse("a .git in " + filepath.Dir(file))
		case name == ".gitignore" || name == ".gitattributes":
			return f.refuse("the file " + file)
		case d.IsDir():
			inner := f.trees[file]
			if inner != nil {
				// Real git takes an emptied folder for one with no repository,
				// which Uncheckout models, and the fake cannot see a .git go.
				inside, err := os.ReadDir(file)
				if err != nil {
					return errors.Wrap(err, "reading an inner repository")
				}
				if len(inside) == 0 && len(inner.repo.objects[inner.repo.commits[inner.head]]) > 0 {
					return f.refuse("an inner repository whose folder was emptied without Uncheckout: " + file)
				}
			}
			switch {
			case !tracked && !wanted(p) && w.repo.isIgnored(p, true):
				return fs.SkipDir
			case inner != nil:
				link, clean, err := f.link(file, inner)
				if err != nil {
					return err
				}
				if !clean {
					changed = append(changed, p)
				}
				held[p] = entry{mode: fileModeGitlink, data: link}
				return fs.SkipDir
			case tracked && recorded != "":
				// An inner repository that is not checked out is an empty folder.
				inside, err := os.ReadDir(file)
				if err != nil {
					return errors.Wrap(err, "reading an inner repository")
				}
				// An empty one is left out of the tree.
				if len(inside) > 0 {
					changed = append(changed, p)
				}
				return fs.SkipDir
			}
			return nil
		case !tracked && w.repo.isIgnored(p, false), leaveOut && files.IsTemporary(d.Name()):
			return nil
		case d.Type()&^fs.ModeSymlink != 0:
			return f.refuse("a file that is not regular: " + file)
		}
		info, err := d.Info()
		if err != nil {
			return errors.Wrap(err, "reading the work tree")
		}
		held[p], err = read(file, info)
		return err
	})
	return held, changed, err
}

// link returns the commit that an inner repository has checked out, and whether
// its files are those of the commit.
func (f *Fake) link(root string, w *worktree) (commit string, clean bool, err error) {
	f.t.Helper()
	if w.head == "" {
		return "", false, f.refuse("an inner repository with no commit: " + root)
	}
	if len(w.unmerged) > 0 {
		return w.head, false, nil
	}
	held, changed, err := f.snapshot(root, w, true)
	if err != nil {
		return "", false, err
	}
	return w.head, len(changed) == 0 && held.id() == w.repo.commits[w.head], nil
}
