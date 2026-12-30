package git

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
)

// FingerprintOptions are those of a fingerprint.
type FingerprintOptions struct {
	// Plan is the absolute path of the plan that the gate belongs to, which is
	// left out when the work tree contains it. Empty leaves out no plan.
	Plan string
	// Timeout is the repository's gate timeout. Zero is the default.
	Timeout time.Duration
}

// entry is one entry of an index, as ls-files -v -s prints it.
type entry struct {
	// tag is in lower case for an assume-unchanged entry, and S or s for a
	// skip-worktree one.
	tag   indexTag
	mode  fileMode
	stage indexStage
	id    string
	path  string
}

// indexTag is what ls-files says of an entry's marks.
type indexTag string

const indexTagSkipWorktree indexTag = "S"

// indexStage is 0, or the side of an unmerged path that an entry holds.
type indexStage string

const indexStageMerged indexStage = "0"

// fileMode is the mode of an entry, as git writes it.
type fileMode string

// asOnDisk are the settings of a fingerprint's commands beside the overrides.
// With them false, git keeps the old mode of a file whose mode changed, and takes
// a file that replaced a link for the link.
var asOnDisk = []string{"core.fileMode=true", "core.symlinks=true"}

// fileModeGitlink is the mode of a repository inside another.
const fileModeGitlink fileMode = "160000"

// Fingerprint writes a tree of the files of the work tree through a copy of the
// index. It never writes the repository's index. The objects stay in the
// repository, since the tree is read later.
func (g *CLI) Fingerprint(ctx context.Context, dir string, o FingerprintOptions) (string, error) {
	timeout := o.Timeout
	if timeout == 0 {
		timeout = gateTimeout
	}
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTimedOut)
	defer cancel()

	// Run from below the root, git would add only what is there.
	root, err := g.Root(ctx, dir)
	if err != nil {
		return "", err
	}
	if _, err := g.Head(ctx, root); err != nil {
		return "", err
	}
	if within(root, g.tempDir) {
		return "", errors.New("the folder for temporary files, " + g.tempDir + ", is inside the work tree " + root)
	}
	// The index and the lock git puts beside it are in a folder of their own,
	// which is removed on every path out.
	temp, err := os.MkdirTemp(g.tempDir, "ratchet-fingerprint-*")
	if err != nil {
		return "", errors.Wrap(err, "making a folder for a temporary index")
	}
	defer func() { _ = os.RemoveAll(temp) }()
	index := filepath.Join(temp, "index")
	if err := g.copyIndex(ctx, root, index); err != nil {
		return "", err
	}

	// Only the temporary index is written. The git that adds the files runs a
	// status in each submodule, which would write that one's index unless told
	// to leave the optional locks alone, so no command here counts as a writer.
	git := func(stdin []byte, args ...string) (output, error) {
		return g.run(ctx, command{
			dir: root, index: index, stdin: stdin, args: args, timeout: timeout, config: asOnDisk,
		})
	}
	list := func() ([]entry, error) {
		out, err := git(nil, "ls-files", "-z", "-v", "-s")
		if err != nil {
			return nil, err
		}
		return parseEntries(records(out.stdout))
	}

	entries, err := list()
	if err != nil {
		return "", err
	}
	// An add would take each unmerged file as it is, conflict markers and all.
	var unmerged, marked []string
	for _, e := range entries {
		// An add keeps the old content of a file that it cannot reach, and exits
		// 0, so each one is looked at here.
		_, err := os.Lstat(filepath.Join(root, e.path))
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", errors.Wrap(err, "reading the files of "+root)
		}
		absent := err != nil
		if e.stage != indexStageMerged {
			if len(unmerged) == 0 || unmerged[len(unmerged)-1] != e.path {
				unmerged = append(unmerged, e.path)
			}
			continue
		}
		// An add passes over an entry marked as assumed unchanged, or as not in
		// the work tree, though the file can be on disk and edited. Such an
		// entry is replaced by one without stat data, so that git reads the file:
		// clearing the mark alone trusts the old stat data, which an edit of the
		// same size in the same second matches. An absent file keeps the second
		// mark, as in a sparse checkout.
		replace := string(e.tag) != strings.ToUpper(string(e.tag))
		if strings.EqualFold(string(e.tag), string(indexTagSkipWorktree)) {
			replace = !absent
		}
		if replace {
			marked = append(marked, string(e.mode)+" "+e.id+" 0\t"+e.path)
		}
	}
	if len(unmerged) > 0 {
		return "", errors.Wrap(&UnmergedError{Paths: unmerged}, root)
	}
	if len(marked) > 0 {
		if _, err := git(zeroed(marked), "update-index", "-z", "--index-info"); err != nil {
			return "", err
		}
	}

	// --sparse adds a file that is outside a sparse checkout's folders.
	added, err := git(nil, "add", "-A", "--sparse", "--", ":/", ":(top,exclude,glob)**/"+files.TemporaryGlob)
	if err != nil {
		return "", err
	}
	// Git exits 0 after it passes over a folder it cannot read, and the tree
	// would lack its files.
	if strings.Contains(string(added.stderr), "could not open directory") {
		return "", errors.New("adding the files of " + root + ": " + strings.TrimSpace(string(added.stderr)))
	}

	entries, err = list()
	if err != nil {
		return "", err
	}
	plan := Relative(root, o.Plan)
	var left, links []string
	for _, e := range entries {
		switch {
		case e.path == plan, files.IsTemporary(path.Base(e.path)):
			left = append(left, e.path)
		case e.mode == fileModeGitlink:
			links = append(links, e.path)
		}
	}
	// A tracked one is still in the index.
	if len(left) > 0 {
		if _, err := git(zeroed(left), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
			return "", err
		}
	}
	if err := g.checkLinks(ctx, root, index, links, timeout); err != nil {
		return "", err
	}

	written, err := git(nil, "write-tree")
	if err != nil {
		return "", err
	}
	tree := strings.TrimSuffix(string(written.stdout), "\n")
	if err := CheckTree(tree); err != nil {
		return "", errors.WithMessage(err, "writing the tree of "+root)
	}
	return tree, nil
}

func parseEntries(lines []string) ([]entry, error) {
	entries := make([]entry, 0, len(lines))
	for _, line := range lines {
		// <tag> SP <mode> SP <id> SP <stage> TAB <path>
		meta, name, tab := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		if !tab || len(fields) != 4 {
			return nil, errors.New("git ls-files printed \"" + line + "\"")
		}
		entries = append(entries, entry{
			tag: indexTag(fields[0]), mode: fileMode(fields[1]), id: fields[2], stage: indexStage(fields[3]), path: name,
		})
	}
	return entries, nil
}

// checkLinks refuses a repository inside the work tree, a submodule or one that
// is only there, that has changes of its own. The tree holds only the commit it
// has checked out, which is put in the index here, because an add passes over a
// submodule that .gitmodules says to ignore. One that is not checked out is left
// out, so that its tree differs from that of the checked out one.
func (g *CLI) checkLinks(ctx context.Context, root, index string, links []string, timeout time.Duration) error {
	var changed, absent []string
	for _, link := range links {
		dir := filepath.Join(root, link)
		inside, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			absent = append(absent, link)
			continue
		}
		if err != nil {
			return errors.Wrap(err, "reading the submodule "+link)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
			// A submodule that is not checked out is an empty folder. Files in
			// one are not in the tree.
			if len(inside) > 0 {
				changed = append(changed, link)
			} else {
				absent = append(absent, link)
			}
			continue
		}
		// Its files are compared as the outer ones are read, so that neither its
		// configuration nor the marks in its index hide a change. A submodule of
		// its own that is not checked out makes its tree differ from its HEAD's.
		tree, err := g.Fingerprint(ctx, dir, FingerprintOptions{Timeout: timeout})
		var submodule *SubmoduleError
		var unmerged *UnmergedError
		if errors.As(err, &submodule) || errors.As(err, &unmerged) {
			changed = append(changed, link)
			continue
		}
		if err != nil {
			return errors.WithMessage(err, "reading the submodule "+link)
		}
		head, err := g.Head(ctx, dir)
		if err != nil {
			return errors.WithMessage(err, "reading the submodule "+link)
		}
		if tree != head.Tree {
			changed = append(changed, link)
			continue
		}
		set := command{dir: root, index: index, config: asOnDisk, args: []string{
			"update-index", "--add", "--cacheinfo", string(fileModeGitlink), head.Commit, link,
		}}
		if _, err := g.run(ctx, set); err != nil {
			return err
		}
	}
	if len(changed) > 0 {
		return errors.Wrap(&SubmoduleError{Paths: changed}, root)
	}
	if len(absent) > 0 {
		remove := command{
			dir: root, index: index, stdin: zeroed(absent), config: asOnDisk,
			args: []string{"update-index", "--force-remove", "-z", "--stdin"},
		}
		if _, err := g.run(ctx, remove); err != nil {
			return err
		}
	}
	return nil
}

// copyIndex copies the work tree's index to the path, with its modification
// time. Git reads a file again when it was changed no earlier than its index was
// written, so a copy with a later time would hide an edit made in the same
// instant as the last add.
func (g *CLI) copyIndex(ctx context.Context, root, to string) error {
	// In a linked work tree the index is not under .git in the root.
	from, err := g.line(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return err
	}
	err = copyWithTime(from, to)
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// With no index, the files that are tracked and ignored are known from HEAD
	// alone.
	_, err = g.run(ctx, command{dir: root, index: to, args: []string{"read-tree", "HEAD"}})
	return err
}

// copyWithTime copies a file and its modification time, both read from one open
// file: git replaces an index by renaming over it.
func copyWithTime(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return errors.Wrap(err, "opening the index")
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil {
		return errors.Wrap(err, "reading the index")
	}
	copied, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.Wrap(err, "making a temporary index")
	}
	_, err = io.Copy(copied, source)
	if cerr := copied.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return errors.Wrap(err, "copying the index")
	}
	return errors.Wrap(os.Chtimes(to, time.Time{}, info.ModTime()), "setting the time of the temporary index")
}

// within reports whether the folder dir is the root or inside it.
func within(root, dir string) bool {
	return Relative(root, filepath.Join(dir, "x")) != ""
}

// Relative returns the path of a file inside the root, with slashes, or "" for
// a file that is not inside it. Links in both are resolved, so that a file
// reached through one is found. CLI and its fake call it.
func Relative(root, file string) string {
	if file == "" {
		return ""
	}
	resolve := func(p string) string {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return resolved
		}
		if parent, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(parent, filepath.Base(p))
		}
		return p
	}
	rel, err := filepath.Rel(resolve(root), resolve(file))
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}
