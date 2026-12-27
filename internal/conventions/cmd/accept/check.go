package main

import (
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

// buildDir holds the results files that make check and make check-live write.
const buildDir = ".build"

// state is how a claim's test ended. A later state outranks an earlier one when
// results or claims disagree, so that one failure is not hidden by a pass.
type state int

const (
	stateNotRun state = iota
	stateUnfinished
	stateSkipped
	statePassed
	stateFailed
)

var stateText = map[state]string{
	stateNotRun:     "did not run, or did not reach its claim",
	stateUnfinished: "did not finish",
	stateSkipped:    "was skipped, or has a subtest that was",
	stateFailed:     "failed, or its package did",
}

// claimState is how a claim ended in one results file. It counts as passed only
// if the test that logged it, the tests above it and its package passed, and no
// subtest under it was skipped.
func claimState(r results, c claim) state {
	tests := r.tests[c.pkg]
	root := tests[c.test]
	if root == nil {
		return stateNotRun
	}
	got := stateNotRun
	for name, t := range tests {
		if name != c.test && !strings.HasPrefix(name, c.test+"/") || !slices.Contains(t.claims, c.criterion) {
			continue
		}
		got = max(got, testState(r, c.pkg, name))
	}
	// The test ended before it reached the call.
	if got == stateNotRun && (root.action == actionFail || root.action == actionSkip) {
		return testState(r, c.pkg, c.test)
	}
	return got
}

func testState(r results, pkg, name string) state {
	var actions []action
	for other, t := range r.tests[pkg] {
		above := strings.HasPrefix(name, other+"/")
		under := strings.HasPrefix(other, name+"/")
		if other == name || above || under && t.action == actionSkip {
			actions = append(actions, t.action)
		}
	}
	actions = append(actions, r.packages[pkg])
	switch {
	case slices.Contains(actions, actionFail):
		return stateFailed
	case slices.Contains(actions, actionSkip):
		return stateSkipped
	case slices.Contains(actions, actionUnfinished):
		return stateUnfinished
	}
	return statePassed
}

// broken reports whether a package failed without running a test, as one does
// that does not compile.
func (r results) broken(pkg string) bool {
	return r.packages[pkg] == actionFail && len(r.tests[pkg]) == 0
}

// failures returns each package and test that failed, in order.
func (r results) failures() []string {
	var names []string
	for pkg, end := range r.packages {
		if end == actionFail {
			names = append(names, pkg)
		}
	}
	for pkg, tests := range r.tests {
		for name, t := range tests {
			if t.action == actionFail {
				names = append(names, pkg+"."+name)
			}
		}
	}
	slices.Sort(names)
	return names
}

// currentResults reads the results of the current source. make check's results
// are required. A live file of other source is left out with a notice, so that
// an old run of a paid service does not stop every later check.
func currentResults(tree string, w io.Writer) ([]results, error) {
	hash, err := sourceHash(tree)
	if err != nil {
		return nil, err
	}
	first, err := readResults(filepath.Join(tree, buildDir, "check.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("there are no test results: run make check")
	}
	if err != nil {
		return nil, err
	}
	if first.source != hash {
		return nil, errors.New("the source changed since make check ran, so its results are refused: run make check")
	}
	if !first.complete() {
		return nil, errors.New("the results of make check are incomplete: run make check")
	}
	all := []results{first}
	live, err := filepath.Glob(filepath.Join(tree, buildDir, "live-*.json"))
	if err != nil {
		return nil, errors.Wrap(err, "listing the live results")
	}
	for _, path := range live {
		r, err := readResults(path)
		if err != nil {
			return nil, err
		}
		why := ""
		switch {
		case r.source != hash:
			why = "the source changed since it ran"
		case !r.complete():
			why = "it is incomplete"
		}
		if why != "" {
			notice := fmt.Sprintf("refused %s/%s: %s\n", buildDir, filepath.Base(path), why)
			if err := write(w, notice); err != nil {
				return nil, err
			}
			continue
		}
		all = append(all, r)
	}
	return all, nil
}

// check is make accept: it fails and names each criterion that has no passing
// test and no evidence line, and each whose claiming test failed. It also fails
// when make check's results hold any failure. An open line is printed and does
// not fail it. With only, it checks the criteria of that file.
func check(tree string, only *string, w io.Writer) error {
	p, err := readProject(tree)
	if err != nil {
		return err
	}
	criteria := p.criteria
	if only != nil {
		if criteria, err = readOnly(*only, p.criteria); err != nil {
			return err
		}
	}
	all, err := currentResults(tree, w)
	if err != nil {
		return err
	}

	var open, unproven []string
	tested, lines := 0, 0
	for _, id := range criteria {
		got := stateNotRun
		var tests []string
		var states []state
		for _, c := range p.claims {
			if c.criterion != id {
				continue
			}
			s := stateNotRun
			for _, r := range all {
				s = max(s, claimState(r, c))
			}
			// No test of a package that did not compile is in the results, so
			// its claims would read as not run, which a line of evidence covers.
			if s == stateNotRun && slices.ContainsFunc(all, func(r results) bool { return r.broken(c.pkg) }) {
				s = stateFailed
			}
			got = max(got, s)
			tests = append(tests, c.pkg+"."+c.test)
			states = append(states, s)
		}
		evidence, hasLine := p.evidence[id]
		switch {
		case got == statePassed:
			tested++
		case got != stateFailed && hasLine && evidence.open:
			open = append(open, "open "+id+": "+evidence.text+"\n")
		case got != stateFailed && hasLine:
			lines++
		case len(tests) == 0:
			unproven = append(unproven, id+": no test claims it, and it has no line in "+evidenceFile)
		default:
			var why []string
			for i, test := range tests {
				if states[i] == got {
					why = append(why, test+" "+stateText[got])
				}
			}
			slices.Sort(why)
			unproven = append(unproven, id+": "+strings.Join(slices.Compact(why), "; "))
		}
	}

	for _, line := range open {
		if err := write(w, line); err != nil {
			return err
		}
	}
	for _, line := range unproven {
		if err := write(w, line+"\n"); err != nil {
			return err
		}
	}
	// The first results are make check's.
	failures := all[0].failures()
	for _, name := range failures {
		if err := write(w, "failed in make check: "+name+"\n"); err != nil {
			return err
		}
	}
	summary := fmt.Sprintf("%d criteria: %d by a passing test, %d by a line of evidence, %d open, %d not proven\n",
		len(criteria), tested, lines, len(open), len(unproven))
	if err := write(w, summary); err != nil {
		return err
	}
	if len(unproven) > 0 {
		return errors.New(fmt.Sprintf("%d of %d criteria are not proven", len(unproven), len(criteria)))
	}
	if len(failures) > 0 {
		return errors.New("make check's results hold a failed test or package: run make check")
	}
	return nil
}
