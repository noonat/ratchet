package testutil

import (
	"bytes"
	"compress/zlib"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Template is a fixture, such as a repository with plans and history, that is
// built once for each test binary and copied for each test, because building one
// starts many processes (ENG-13).
type Template struct {
	build func(t testing.TB, dir string)
	once  sync.Once
	// dir is where the fixture was built, empty until it has been.
	dir string
}

// NewTemplate returns a template that build makes in the folder it is given,
// which is empty and whose links are resolved. build fails its test if it cannot
// make all of it.
func NewTemplate(build func(t testing.TB, dir string)) *Template {
	return &Template{build: build}
}

// Copy returns a folder of the test's own that holds a copy of the fixture, with
// the template's path replaced by the copy's in every file and link. The test
// fails when the copy still holds the template's path, as it does when the path
// is inside a compressed git object, which is not rewritten. It also fails when
// the fixture holds a pack file, in which a path cannot be looked for, so build
// must not run git gc or git repack.
func (tp *Template) Copy(t testing.TB) string {
	t.Helper()
	tp.once.Do(func() {
		// Main removes the folder with its others, after every test.
		dir, err := os.MkdirTemp(original.templates, "")
		if err == nil {
			dir, err = filepath.EvalSymlinks(dir)
		}
		if err != nil {
			t.Fatal(err)
		}
		tp.build(t, dir)
		tp.dir = dir
	})
	if tp.dir == "" {
		t.Fatal("testutil: the test that built the template failed")
	}
	to, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := copyTree(tp.dir, to); err != nil {
		t.Fatal(err)
	}
	found, err := holding(to, tp.dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(found, packSuffix) {
		t.Fatalf("testutil: the template holds the pack %s, in which a path cannot be found; "+
			"build it without git gc or git repack", found)
	}
	if found != "" {
		t.Fatalf("testutil: %s in the copy still holds the template's path %s", found, tp.dir)
	}
	return to
}

// copyTree copies the folder from into the folder to, which exists, with each
// file's mode and time, and replaces from by to in what the files and links
// hold.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, relative)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if relative == "." {
				return nil
			}
			return os.Mkdir(target, info.Mode().Perm()|0o700)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(strings.ReplaceAll(link, from, to), target)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content = bytes.ReplaceAll(content, []byte(from), []byte(to))
		// Git's objects are read-only.
		if err := os.WriteFile(target, content, info.Mode().Perm()); err != nil {
			return err
		}
		// Git takes a file that is as old as its index for one that may have
		// changed, and the order of their times is kept.
		return os.Chtimes(target, info.ModTime(), info.ModTime())
	})
}

// packSuffix ends the name of a git pack, whose objects are compressed one by
// one and as differences from each other.
const packSuffix = ".pack"

// holding returns a file or link under dir that holds the path, or a pack file,
// or "". A file that is a zlib stream, as a loose git object is, is read both as
// it is and as what it holds.
func holding(dir, path string) (string, error) {
	found := ""
	err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(file, packSuffix) {
			found = file
			return fs.SkipAll
		}
		var content []byte
		if d.Type()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(file)
			if err != nil {
				return err
			}
			content = []byte(link)
		} else if content, err = os.ReadFile(file); err != nil {
			return err
		}
		held := bytes.Contains(content, []byte(path))
		if r, err := zlib.NewReader(bytes.NewReader(content)); err == nil && !held {
			// What is not a zlib stream after all only fails to be read.
			inflated, _ := io.ReadAll(r)
			held = bytes.Contains(inflated, []byte(path))
		}
		if held {
			found = file
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}
