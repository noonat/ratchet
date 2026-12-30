package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/markdown"
)

// field is a key that a mapping allows, with what reads its value into a T.
// Every mapping of a plan is read through a table of them, so that no allowed
// key goes unchecked.
type field[T any] struct {
	name     string
	required bool
	read     func(into *T, v markdown.Value) []markdown.Problem
}

func names[T any](fields []field[T]) []string {
	var names []string
	for _, f := range fields {
		names = append(names, f.name)
	}
	return names
}

// readFields reads a mapping by its table, in the table's order. missing is the
// line that a required key that is not there is reported at.
func readFields[T any](into *T, v markdown.Value, fields []field[T], missing int) []markdown.Problem {
	entries, problems := v.Mapping(names(fields)...)
	for _, f := range fields {
		i := slices.IndexFunc(entries, func(e markdown.Entry) bool { return e.Key == f.name })
		switch {
		case i >= 0:
			problems = append(problems, f.read(into, entries[i].Value)...)
		// A key with no value is there, and has its own problem.
		case f.required && v.IsMapping() && !slices.ContainsFunc(v.Keys(), func(k markdown.Key) bool { return k.Name == f.name }):
			problems = append(problems, markdown.Problem{Line: missing, Message: fmt.Sprintf("%s has no %q key", v.Name(), f.name)})
		}
	}
	return problems
}

// wrong is the problem of a value of the right type that is not allowed.
func wrong(v markdown.Value, format string, args ...any) []markdown.Problem {
	return []markdown.Problem{{Line: v.Line(), Message: fmt.Sprintf(format, args...)}}
}

// text reads a text value. A blank one cannot mean anything, and is not read as
// a key that was left out (FMT-2).
func text(v markdown.Value) (string, []markdown.Problem) {
	s, problem := v.Text()
	if problem != nil {
		return "", []markdown.Problem{*problem}
	}
	if strings.TrimSpace(s) == "" {
		return "", wrong(v, "%s is empty", v.Name())
	}
	return s, nil
}

// eachText reads a list of text, and passes each item that can be read on.
func eachText(v markdown.Value, read func(item markdown.Value, s string) []markdown.Problem) []markdown.Problem {
	items, problems := v.List()
	for _, item := range items {
		s, found := text(item)
		if found == nil {
			found = read(item, s)
		}
		problems = append(problems, found...)
	}
	return problems
}

// optional returns the fields with none of them required.
func optional[T any](fields []field[T]) []field[T] {
	found := slices.Clone(fields)
	for i := range found {
		found[i].required = false
	}
	return found
}
