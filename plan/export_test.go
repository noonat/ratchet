package plan

import "strings"

// Checked runs the check of an edit's result on its own, with a result that no
// edit would make, as a test of it needs.
func Checked(before, after []byte, states map[string]State, rows []Row, replaced ...Span) error {
	return Parse(before).check(before, result{content: after, states: states, rows: rows, replaced: replaced})
}

// Span is a range of the content that an edit says it replaces.
type Span = span

// Replaced is the span of the bytes from start to end, with size bytes in their
// place.
func Replaced(start, end, size int) Span {
	return span{start: start, end: end, text: strings.Repeat(" ", size)}
}

// CountParses calls count for every parse, until the returned function is
// called. A test that uses it cannot be parallel.
func CountParses(count func()) (stop func()) {
	parsed = count
	return func() { parsed = nil }
}

// RaiseVersionBy is RaiseVersion of a Ratchet that reads the versions up to
// supported, as a test of a newer one needs.
func RaiseVersionBy(to, supported int) Edit { return raiseVersion(to, supported) }

// CheckedValues is Checked for new values of front matter keys.
func CheckedValues(before, after []byte, id string, version int, priority *Priority) error {
	keys := []string{"ratchet", "plan", "priority"}
	return Parse(before).check(before, result{content: after, keys: keys, id: id, version: version, priority: priority})
}
