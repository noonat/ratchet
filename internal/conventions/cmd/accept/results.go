package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

// hashedDotNames are the names starting with a dot that are source. The others,
// such as .git, .build and a tool's local settings, are not.
var hashedDotNames = []string{".github", ".gitignore", ".golangci.yml"}

// sourceHash is a hash of the names and contents of the source files. Tests read
// more than Go files, such as the documents and the Makefile, so every file
// counts.
func sourceHash(tree string) (string, error) {
	hash := sha256.New()
	// WalkDir visits names in lexical order, so the hash does not depend on the
	// file system.
	err := filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "walking the module")
		}
		if p != tree && strings.HasPrefix(d.Name(), ".") && !slices.Contains(hashedDotNames, d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		var content []byte
		switch {
		case d.Type().IsRegular():
			content, err = os.ReadFile(p)
		case d.Type()&fs.ModeSymlink != 0:
			var target string
			target, err = os.Readlink(p)
			content = []byte(target)
		default:
			return nil
		}
		if err != nil {
			return errors.Wrap(err, "reading a source file")
		}
		name, err := filepath.Rel(tree, p)
		if err != nil {
			return errors.Wrap(err, "walking the module")
		}
		// The lengths keep one file's end apart from the next one's name.
		_, err = fmt.Fprintf(hash, "%d %s %d %s", len(name), filepath.ToSlash(name), len(content), content)
		return errors.Wrap(err, "hashing a source file")
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// action is the Action of a line of a results file.
type action string

const (
	actionPass   action = "pass"
	actionFail   action = "fail"
	actionSkip   action = "skip"
	actionOutput action = "output"
	// actionSource marks the first line of a results file. It has no package,
	// so the report program passes over it.
	actionSource action = "source"
	// actionUnfinished is the end of a test or package that has none.
	actionUnfinished action = ""
)

// event is one line of a results file: the source line, or a line of go test
// -json.
type event struct {
	Action  action
	Source  string `json:",omitempty"`
	Package string `json:",omitempty"`
	Test    string `json:",omitempty"`
	Output  string `json:",omitempty"`
}

// sourceLine is written before the tests run, so that a file edited while they
// run does not match the results.
func sourceLine(tree string) (string, error) {
	hash, err := sourceHash(tree)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(event{Action: actionSource, Source: hash})
	if err != nil {
		return "", errors.Wrap(err, "encoding the source line")
	}
	return string(encoded) + "\n", nil
}

// claimLine matches the line that testutil.Covers logs, as go test prints it.
var claimLine = regexp.MustCompile(`^ +[^ ]+\.go:[0-9]+: testutil\.Covers: ([A-Z]+-[0-9]+/[0-9]+)\n$`)

// outcome is how one test ended.
type outcome struct {
	// action is actionPass, actionFail, actionSkip or actionUnfinished.
	action action
	claims []string
}

// results is one results file.
type results struct {
	source   string
	packages map[string]action
	tests    map[string]map[string]*outcome
}

func readResults(path string) (results, error) {
	r := results{packages: map[string]action{}, tests: map[string]map[string]*outcome{}}
	f, err := os.Open(path)
	if err != nil {
		return r, errors.Wrap(err, "opening the test results")
	}
	defer func() { _ = f.Close() }()
	in := bufio.NewReader(f)
	for first := true; ; first = false {
		text, readErr := in.ReadBytes('\n')
		var e event
		// A line that is not an event is output of the build.
		if json.Unmarshal(text, &e) == nil {
			if first && e.Action == actionSource {
				r.source = e.Source
			}
			r.add(e)
		}
		if readErr == io.EOF {
			return r, nil
		}
		if readErr != nil {
			return r, errors.Wrap(readErr, "reading the test results")
		}
	}
}

// complete reports whether the results hold a package, and an end for each.
func (r results) complete() bool {
	for _, end := range r.packages {
		if end == actionUnfinished {
			return false
		}
	}
	return len(r.packages) > 0
}

func (r results) add(e event) {
	if e.Package == "" {
		return
	}
	if _, ok := r.packages[e.Package]; !ok {
		r.packages[e.Package] = actionUnfinished
	}
	ended := e.Action == actionPass || e.Action == actionFail || e.Action == actionSkip
	if e.Test == "" {
		if ended {
			r.packages[e.Package] = e.Action
		}
		return
	}
	if r.tests[e.Package] == nil {
		r.tests[e.Package] = map[string]*outcome{}
	}
	t := r.tests[e.Package][e.Test]
	if t == nil {
		t = &outcome{}
		r.tests[e.Package][e.Test] = t
	}
	if ended {
		t.action = e.Action
	}
	if m := claimLine.FindStringSubmatch(e.Output); e.Action == actionOutput && m != nil {
		t.claims = append(t.claims, m[1])
	}
}
