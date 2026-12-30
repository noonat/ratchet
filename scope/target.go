package scope

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
)

// Target is a file that a command was given to make a plan of.
type Target struct {
	// Path is the path to write, which is absolute and has no link resolved.
	Path string
	// File is the file that Path leads to, with every link resolved.
	File string
	// Exists reports whether File already exists.
	Exists bool
	// Shown is File from the folder of the caller, as output writes a path.
	Shown string
}

// NewTarget reads a path that was written by a caller in the folder dir. It
// refuses what no write could make a plan of: a folder, a link to nothing, and
// a file whose folder is not there.
func NewTarget(dir, written string) (Target, error) {
	dir, err := workingDir(dir)
	if err != nil {
		return Target{}, err
	}
	t := Target{Path: atFolder(dir, written)}
	found := func(file string, exists bool) (Target, error) {
		t.File, t.Exists, t.Shown = file, exists, Shown(dir, file)
		return t, nil
	}
	refuse := func(what string) (Target, error) {
		return Target{}, &api.Refusal{Code: api.CodeNoSuchPath, Message: t.Path + ": " + what, Path: t.Path}
	}
	folder, base := filepath.Split(t.Path)
	if base == "" || base == "." || base == ".." {
		return refuse("it names a folder; give the path of a file")
	}
	info, err := os.Stat(t.Path)
	switch {
	case err == nil && info.IsDir():
		return refuse("it is a folder; give the path of a file")
	case err == nil:
		return found(realPath(t.Path), true)
	case !absent(err):
		return Target{}, unreadable(t.Path, err)
	}
	// Creating what a link leads to would be a guess at what the link is for.
	// What is there now and is no dangling link was created since the Stat.
	if info, err := os.Lstat(t.Path); err == nil {
		if _, err := os.Stat(t.Path); info.Mode()&fs.ModeSymlink != 0 && absent(err) {
			return refuse("it is a link to a file that is not there")
		}
		return found(realPath(t.Path), true)
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return refuse("there is no folder at " + strings.TrimRight(folder, string(filepath.Separator)) + "; create it first")
	}
	return found(filepath.Join(realPath(folder), base), false)
}

// IsPlanName reports a file name that a search of a folder reads (DIS-2).
func IsPlanName(file string) bool { return isMarkdown(file) }

// Unlisted says where the file, which has no link in its path, is for a listing
// that does not hold it: outside every folder of the scope, or in one of them
// under a folder that a search passes over.
func (l *Listing) Unlisted(file string) (outside, underHidden bool) {
	for _, root := range l.folders {
		if below, found := strings.CutPrefix(file, root+string(filepath.Separator)); found {
			return false, slices.ContainsFunc(strings.Split(filepath.Dir(below), string(filepath.Separator)), hidden)
		}
	}
	return true, false
}
