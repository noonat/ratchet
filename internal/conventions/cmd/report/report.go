package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

const (
	// slowMark is the line testutil.Slow logs. This package cannot import
	// testutil, which only test files import (ENG-18).
	slowMark    = "testutil.Slow: marked slow"
	slowSeconds = 1.0
)

// action is the Action of an event.
type action string

const (
	actionPass        action = "pass"
	actionFail        action = "fail"
	actionSkip        action = "skip"
	actionOutput      action = "output"
	actionBuildOutput action = "build-output"
)

// event is one line of go test -json. See go doc test2json.
type event struct {
	Action  action
	Package string
	Test    string
	Elapsed float64
	Output  string
}

// printer writes to w until a write fails, and keeps that first error, so that
// report can return it and make check can fail when the results are lost.
type printer struct {
	w   io.Writer
	err error
}

func (p *printer) print(s string) {
	if p.err == nil {
		_, err := io.WriteString(p.w, s)
		p.err = errors.Wrap(err, "writing the results")
	}
}

type test struct {
	name    string
	output  strings.Builder
	result  action
	elapsed float64
	slow    bool
	// ended says that the test's result has been read, as a line or an event.
	ended bool
	// after is what the test is credited with though it did not write it as
	// it ran: go test credits what the process writes to the test that last
	// said it was running, which can be one that passed.
	after strings.Builder
}

type pkg struct {
	output strings.Builder
	tests  map[string]*test
	// order holds the tests as they first appear, because a map has no order.
	order []*test
	// dumping says that a panic or a fatal error has begun to be written.
	dumping bool
}

func (p *pkg) test(name string) *test {
	t := p.tests[name]
	if t == nil {
		t = &test{name: name}
		p.tests[name] = t
		p.order = append(p.order, t)
	}
	return t
}

// record keeps a line of a test's output.
func (p *pkg) record(t *test, line string) {
	t.output.WriteString(line)
	t.slow = t.slow || strings.Contains(line, slowMark)
	p.dumping = p.dumping || strings.HasPrefix(line, "panic: ") || strings.HasPrefix(line, "fatal error: ")
	// A subtest's result line is indented.
	result := strings.TrimLeft(line, " ")
	switch {
	case p.dumping || t.ended:
		t.after.WriteString(line)
	case strings.HasPrefix(result, "--- PASS: "+t.name+" "), strings.HasPrefix(result, "--- SKIP: "+t.name+" "):
		t.ended = true
	}
}

// marked reports whether the test or a test above it called testutil.Slow. A
// subtest is part of the test that was marked.
func (p *pkg) marked(name string) bool {
	for {
		if t := p.tests[name]; t != nil && t.slow {
			return true
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return false
		}
		name = name[:i]
	}
}

func report(in io.Reader, w io.Writer) error {
	out := &printer{w: w}
	pkgs := map[string]*pkg{}
	var unmarked []string
	r := bufio.NewReader(in)
	for {
		line, readErr := r.ReadBytes('\n')
		if len(line) > 0 {
			var e event
			if json.Unmarshal(line, &e) != nil {
				// Not an event, so pass it through.
				out.print(string(line))
			} else {
				unmarked = append(unmarked, handle(pkgs, e, out)...)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.Wrap(readErr, "reading the test results")
		}
	}
	if len(unmarked) > 0 {
		out.print(fmt.Sprintf("tests over %gs that did not call testutil.Slow:\n", slowSeconds))
		for _, s := range unmarked {
			out.print("  " + s + "\n")
		}
	}
	return out.err
}

// handle records one event, prints what is complete, and returns the unmarked
// slow tests of a package that has finished.
func handle(pkgs map[string]*pkg, e event, out *printer) []string {
	// A compiler error has an import path and no package.
	if e.Action == actionBuildOutput {
		out.print(e.Output)
		return nil
	}
	if e.Package == "" {
		return nil
	}
	p := pkgs[e.Package]
	if p == nil {
		p = &pkg{tests: map[string]*test{}}
		pkgs[e.Package] = p
	}
	if e.Test != "" {
		t := p.test(e.Test)
		switch e.Action {
		case actionOutput:
			p.record(t, e.Output)
		case actionPass, actionFail, actionSkip:
			t.result, t.elapsed, t.ended = e.Action, e.Elapsed, true
		}
		return nil
	}
	switch e.Action {
	case actionOutput:
		if e.Output != "PASS\n" {
			p.output.WriteString(e.Output)
		}
		return nil
	case actionPass, actionFail, actionSkip:
	default:
		return nil
	}
	var unmarked []string
	for _, t := range p.order {
		// A test with no result was running when the package's process
		// stopped, as after a panic or a timeout.
		switch {
		case t.result != actionPass && t.result != actionSkip:
			out.print(t.output.String())
		case e.Action == actionFail:
			out.print(t.after.String())
		}
		if t.elapsed > slowSeconds && !p.marked(t.name) {
			unmarked = append(unmarked, fmt.Sprintf("%s.%s %.2fs", e.Package, t.name, t.elapsed))
		}
	}
	out.print(p.output.String())
	delete(pkgs, e.Package)
	return unmarked
}
