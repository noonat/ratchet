package scope

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

// atFolder returns a path of a settings file or a flag: absolute, or relative
// to the folder. It does not clean the path, because removing "link/.." from
// the text names another folder than the system would open.
func atFolder(folder, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return folder + string(filepath.Separator) + p
}

// realPath resolves the links of a path. What is not there is kept as it is
// written, after the folder that is there is resolved. It is not cleaned,
// because removing "nothing/.." would name a path that the system cannot open.
func realPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	parent, last := filepath.Split(strings.TrimRight(p, string(filepath.Separator)))
	if parent == "" || parent == p {
		return p
	}
	return strings.TrimRight(realPath(parent), string(filepath.Separator)) + string(filepath.Separator) + last
}

// missingPart returns the shortest leading part of an absolute path that is not
// there, and the path when every part is.
func missingPart(p string) string {
	for i := 1; i < len(p); i++ {
		if p[i] == filepath.Separator {
			if _, err := os.Stat(p[:i]); err != nil {
				return p[:i]
			}
		}
	}
	return p
}

// within reports a path that is the root or is below it. Both are cleaned.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// errLeaves is the error of a directory that is outside its repository.
var errLeaves = errors.New("it leads outside the repository")

// below returns the directory that dir names inside the root, which is a real
// path. The directory may not be there yet, because a step can create the one
// its own gate runs in (DIS-6). Each part that is there is resolved in turn, and
// ".." goes up from where the parts before it lead, as it does for the system.
// The text is not cleaned first: with "out" a link, "out/.." is not the root.
func below(root, dir string) (string, error) {
	if path.IsAbs(dir) {
		return "", errLeaves
	}
	current, folder, missing := root, true, false
	for part := range strings.SplitSeq(dir, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			// Where a part that is not there will lead cannot be known.
			if missing || !folder {
				return "", errors.New(`it goes up with ".." from a folder that is not there`)
			}
			current = filepath.Dir(current)
			if !within(root, current) {
				return "", errLeaves
			}
			continue
		}
		next := filepath.Join(current, part)
		if missing {
			current = next
			continue
		}
		info, err := os.Lstat(next)
		switch {
		case absent(err):
			current, missing = next, true
			continue
		case err != nil:
			return "", errors.Wrap(err, "reading the directory")
		case info.Mode()&os.ModeSymlink != 0:
			// A link to nothing is refused, since what it will lead to cannot
			// be known.
			target, err := filepath.EvalSymlinks(next)
			if err != nil {
				return "", errors.Wrapf(err, "following the link %s", next)
			}
			if info, err = os.Stat(target); err != nil {
				return "", errors.Wrapf(err, "following the link %s", next)
			}
			next = target
		}
		if !within(root, next) {
			return "", errLeaves
		}
		current, folder = next, info.IsDir()
	}
	return current, nil
}

// WorkTreeRoot returns the nearest of the directory and its parents that is the
// root of a git work tree, and "" when none is, without running git. The
// directory is a real path, which may not be there.
func WorkTreeRoot(dir string) string {
	for {
		marker := filepath.Join(dir, ".git")
		info, err := os.Stat(marker)
		// As git does, this passes over a .git folder in which no HEAD can be
		// found: an empty one, or another user's that cannot be searched. A
		// linked work tree and a submodule have a .git file instead.
		if err == nil && info.IsDir() {
			_, err = os.Lstat(filepath.Join(marker, "HEAD"))
		}
		if err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
