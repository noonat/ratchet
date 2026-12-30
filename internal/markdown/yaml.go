package markdown

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/noonat/ratchet/internal/errors"
)

// Problem is something wrong with YAML, at a line of the file.
type Problem struct {
	// Line is the file line where the problem was detected.
	Line int
	// Message describes the problem.
	Message string
	// First is set when the trouble is after a first document that parsed: a
	// second document, or text after a line that ends the first. It is only for
	// asking whose the file is, because what follows it is not read.
	First *Value
}

// Value is a YAML value of front matter or of a fenced block. Reading it checks
// it, so a value that nothing reads is not checked.
type Value struct {
	source *yamlSource
	// node is nil for a document with no content.
	node *yaml.Node
	// name is what a message calls the value.
	name string
	// broken is set on the value of content that did not parse.
	broken *Problem
}

// Entry is a key of a mapping with its value.
type Entry struct {
	// Key is the text of the mapping key.
	Key string
	// Line is the file line where the key starts.
	Line int
	// Value is the YAML value associated with the key.
	Value Value
}

// yamlSource holds the lines of a document as the YAML parser counts them,
// which is not as the file does: NEL and the Unicode line and paragraph
// separators end a line in YAML.
type yamlSource struct {
	lines []yamlLine
}

type yamlLine struct {
	text []rune
	// file is the original file line containing the YAML line.
	file int
	// offset is the number of bytes before the YAML line on that file line.
	offset int
}

func newYAMLSource(content string, firstLine int) *yamlSource {
	s := &yamlSource{lines: []yamlLine{{file: firstLine}}}
	file := firstLine
	// The parser's columns do not count a byte order mark.
	rest := strings.TrimPrefix(content, "\ufeff")
	offset := len(content) - len(rest)
	s.lines[0].offset = offset
	for _, r := range rest {
		offset += utf8.RuneLen(r)
		switch r {
		case '\n':
			file++
			offset = 0
			fallthrough
		case '\u0085', '\u2028', '\u2029':
			s.lines = append(s.lines, yamlLine{file: file, offset: offset})
		default:
			last := &s.lines[len(s.lines)-1]
			last.text = append(last.text, r)
		}
	}
	return s
}

// line returns the line of the file that holds the node.
func (s *yamlSource) line(n *yaml.Node) int {
	return s.lines[min(max(n.Line, 1), len(s.lines))-1].file
}

// offset returns the bytes of the node's line of the file that come before it.
func (s *yamlSource) offset(n *yaml.Node) int {
	if n.Line < 1 || n.Line > len(s.lines) {
		return 0
	}
	line := s.lines[n.Line-1]
	return line.offset + len(string(line.text[:min(max(n.Column-1, 0), len(line.text))]))
}

// first returns the character where the node starts.
func (s *yamlSource) first(n *yaml.Node) rune {
	if n.Line < 1 || n.Line > len(s.lines) {
		return 0
	}
	text := s.lines[n.Line-1].text
	if n.Column < 1 || n.Column > len(text) {
		return 0
	}
	return text[n.Column-1]
}

// ParseYAML parses content whose first line is firstLine of the file. what is
// what a message calls the whole of it, such as "front matter".
//
// With a problem, the value holds nothing: every read of it returns the problem
// again, so a caller that drops the problem cannot take the content for empty.
func ParseYAML(content string, firstLine int, what string) (Value, *Problem) {
	v := Value{source: newYAMLSource(content, firstLine), name: what}
	first, second, err := decode(content)
	if first != nil && len(first.Content) > 0 {
		v.node = first.Content[0]
	}
	var problem *Problem
	switch {
	case err != nil:
		message := yamlMessage(err)
		line := errorLine(content, message)
		problem = &Problem{Line: firstLine + line - 1, Message: what + " is not valid YAML: " + message}
		// A marker below the failure has no part in it. An indented or a flow
		// mapping also ends the first document, and there the rest is a mistake
		// and not another document.
		lines := slices.Collect(strings.Lines(content))
		before := strings.Join(lines[:min(line, len(lines))], "")
		if first != nil && documentMarker.MatchString(leadingMarker.ReplaceAllString(before, "")) {
			parsed := v
			problem.First = &parsed
		}
	// The YAML decoder reads one document, so everything after a second ---
	// would be left out silently.
	case second != nil:
		parsed := v
		problem = &Problem{Line: v.source.line(second), Message: what + " holds a second YAML document", First: &parsed}
	default:
		return v, nil
	}
	return Value{name: what, broken: problem}, problem
}

// documentMarker matches a line that ends or starts a document.
var documentMarker = regexp.MustCompile(`(?m)^(\.\.\.|---)([ \t]|$)`)

// leadingMarker matches a --- that starts the first document, with the blank
// and comment lines above it. It ends no document.
var leadingMarker = regexp.MustCompile(`\A([ \t]*(#.*)?\r?\n)*---([ \t].*)?(\r?\n|\z)`)

// OpeningLines bounds how much of an unclosed front matter is read. A listing
// reads every note in a folder, and each try parses a whole prefix.
const OpeningLines = 100

// OpeningKeys reads the longest start of content that parses as YAML, and
// reports whether it is a mapping, with its keys, and whether that start is all
// of the lines that are read. It is for content that can run on into Markdown,
// and it does not look for the line of an error, which costs more than the
// rest.
func OpeningKeys(content string) (keys []Key, mapping, whole bool) {
	lines := slices.Collect(strings.Lines(content))
	for n := min(len(lines), OpeningLines); n > 0; n-- {
		prefix := strings.Join(lines[:n], "")
		first, _, err := decode(prefix)
		if err != nil {
			continue
		}
		v := Value{source: newYAMLSource(prefix, 2)}
		if first != nil && len(first.Content) > 0 {
			v.node = first.Content[0]
		}
		return v.Keys(), v.IsMapping(), n == min(len(lines), OpeningLines)
	}
	return nil, false, false
}

// decode returns the first two documents of the content, and nil for one that
// is not there. The first is returned with an error from the second.
func decode(content string) (first, second *yaml.Node, err error) {
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(content)))
	for _, document := range []**yaml.Node{&first, &second} {
		var node yaml.Node
		if err := decoder.Decode(&node); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return first, nil, errors.Wrap(err, "parsing YAML")
		}
		*document = &node
	}
	return first, second, nil
}

var yamlPrefix = regexp.MustCompile(`^parsing YAML: yaml: (line \d+: )?`)

func yamlMessage(err error) string {
	return yamlPrefix.ReplaceAllString(err.Error(), "")
}

// exactSteps is how many lines back errorLine looks one at a time.
const exactSteps = 200

// errorLine returns the line of content, from 1, that the parser fails at with
// message. The number in the parser's own error is not used: it is one low for
// some errors, gives the start of an outer collection for others, and is left
// out on the first line. The line returned is instead the last one that has to
// be there for the same failure.
func errorLine(content, message string) int {
	lines := slices.Collect(strings.Lines(content))
	fails := func(n int) bool {
		if n < 1 {
			return false
		}
		_, _, err := decode(strings.Join(lines[:n], ""))
		return err != nil && yamlMessage(err) == message
	}
	// The prefixes that fail this way are not all in one run, so the search
	// steps back a line at a time. Each try parses a whole prefix, and one line
	// at a time took seconds for an open quote above thousands of lines, so far
	// from the end the steps double and then halve. That can pass over a prefix
	// that does not fail this way, and give a line above the right one.
	n, step := len(lines), 1
	for fails(n - step) {
		n -= step
		if len(lines)-n >= exactSteps {
			step *= 2
		}
	}
	for step /= 2; step > 0; step /= 2 {
		if fails(n - step) {
			n -= step
		}
	}
	return max(n, 1)
}

// Name is what a message calls the value, such as "front matter" or "acks" in
// quotes.
func (v Value) Name() string {
	return v.name
}

// Line returns the line of the file where the value starts, and 0 for a
// document with no content.
func (v Value) Line() int {
	if v.node == nil {
		return 0
	}
	return v.source.line(v.node)
}

// Offset returns the bytes that come before the value in its line of the file.
func (v Value) Offset() int {
	if v.node == nil {
		return 0
	}
	return v.source.offset(v.node)
}

// Flow reports a collection written in brackets or braces, whose entries do not
// each have their own lines.
func (v Value) Flow() bool {
	return v.node != nil && v.node.Style&yaml.FlowStyle != 0
}

// Key is a scalar key of a YAML mapping.
type Key struct {
	// Name is the text of the key.
	Name string
	// Line is the file line where the key starts.
	Line int
	// Offset is the number of bytes before the key on that file line.
	Offset int
}

// Keys returns every key of a mapping that is a scalar, unchecked, and nothing
// for any other value.
func (v Value) Keys() []Key {
	if !v.IsMapping() {
		return nil
	}
	var keys []Key
	for i := 0; i+1 < len(v.node.Content); i += 2 {
		if key := v.node.Content[i]; key.Kind == yaml.ScalarNode {
			keys = append(keys, Key{Name: key.Value, Line: v.source.line(key), Offset: v.source.offset(key)})
		}
	}
	return keys
}

// IsMapping reports a mapping, for a value that may be one or text.
func (v Value) IsMapping() bool {
	return v.node != nil && v.node.Kind == yaml.MappingNode
}

func (v Value) problem(format string, args ...any) *Problem {
	return &Problem{Line: v.Line(), Message: v.name + " " + fmt.Sprintf(format, args...)}
}

// refused returns the problem of an alias, an anchor or a tag. YAML drops a tag
// from the text, so run: ! grep -q x would run without its !.
func (v Value) refused() *Problem {
	n := v.node
	switch {
	case n.Kind == yaml.AliasNode:
		return v.problem("is a YAML alias, which is not supported; quote a value that starts with *")
	case n.Anchor != "":
		return v.problem("has a YAML anchor, which is not supported; quote a value that starts with &")
	// The source shows every tag, and a lone ! leaves no trace on the node.
	case v.source.first(n) == '!' && !startsWithItsKey(n):
		return v.problem("has a YAML tag, which is not supported; quote a value that starts with !")
	}
	return nil
}

// startsWithItsKey reports a mapping that starts where its first key does, so
// that what is there is the key's.
func startsWithItsKey(n *yaml.Node) bool {
	return n.Kind == yaml.MappingNode && len(n.Content) > 0 &&
		n.Content[0].Line == n.Line && n.Content[0].Column == n.Column
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null"
}

func (v Value) kind() string {
	switch {
	case v.node == nil || isNull(v.node):
		return "empty"
	case v.node.Kind == yaml.MappingNode:
		return "a mapping"
	case v.node.Kind == yaml.SequenceNode:
		return "a list"
	}
	return fmt.Sprintf("%q", v.node.Value)
}

// expect returns the problem of a value that is refused or is not of the kind.
func (v Value) expect(kind yaml.Kind, wanted string) *Problem {
	if v.broken != nil {
		return v.broken
	}
	if v.node != nil {
		if p := v.refused(); p != nil {
			return p
		}
		if v.node.Kind == kind {
			return nil
		}
	}
	return v.problem("has to be %s, not %s", wanted, v.kind())
}

// Mapping returns the entries whose keys are allowed and have a value, and the
// problems with the others, in the order of the file. A document with no
// content is an empty mapping.
func (v Value) Mapping(allowed ...string) ([]Entry, []Problem) {
	if v.node == nil && v.broken == nil {
		return nil, nil
	}
	if p := v.expect(yaml.MappingNode, "a mapping"); p != nil {
		return nil, []Problem{*p}
	}
	var entries []Entry
	var problems []Problem
	seen := map[string]int{}
	for i := 0; i+1 < len(v.node.Content); i += 2 {
		key := Value{source: v.source, node: v.node.Content[i], name: "a key of " + v.name}
		value := Value{source: v.source, node: v.node.Content[i+1], name: fmt.Sprintf("%q", key.node.Value)}
		report := func(format string, args ...any) {
			problems = append(problems, Problem{Line: key.Line(), Message: fmt.Sprintf(format, args...)})
		}
		if p := key.expect(yaml.ScalarNode, "text"); p != nil {
			problems = append(problems, *p)
			continue
		}
		name := key.node.Value
		if first, ok := seen[name]; ok {
			report("%s has the key %q twice, first at line %d", v.name, name, first)
			continue
		}
		seen[name] = key.Line()
		switch {
		case !slices.Contains(allowed, name):
			suggestion := ""
			if near, ok := NearMiss(name, allowed); ok {
				suggestion = fmt.Sprintf("; did you mean %q?", near)
			}
			report("%s has an unknown key %q%s", v.name, name, suggestion)
		case isNull(value.node):
			report("%q has no value", name)
		default:
			entries = append(entries, Entry{Key: name, Line: key.Line(), Value: value})
		}
	}
	return entries, problems
}

// List returns the items of a list, and the problems of the items that have no
// value.
func (v Value) List() ([]Value, []Problem) {
	if p := v.expect(yaml.SequenceNode, "a list"); p != nil {
		return nil, []Problem{*p}
	}
	var items []Value
	var problems []Problem
	for _, node := range v.node.Content {
		item := Value{source: v.source, node: node, name: "an item of " + v.name}
		if isNull(node) {
			problems = append(problems, *item.problem("has no value"))
			continue
		}
		items = append(items, item)
	}
	return items, problems
}

// Text returns a scalar's text whatever type YAML would give it, so that 081 is
// not the number 81 and 0127 is not an octal number (ENG-5). The escapes of a
// quoted scalar are resolved.
func (v Value) Text() (string, *Problem) {
	if p := v.expect(yaml.ScalarNode, "text"); p != nil {
		return "", p
	}
	return v.node.Value, nil
}

// Int reads a whole number written in decimal digits, without quotes, a sign
// or a leading zero, which YAML would read as octal.
func (v Value) Int() (int, *Problem) {
	const wanted = "a whole number without quotes"
	if p := v.expect(yaml.ScalarNode, wanted); p != nil {
		return 0, p
	}
	if v.node.ShortTag() == "!!int" && decimal.MatchString(v.node.Value) {
		if n, err := strconv.Atoi(v.node.Value); err == nil {
			return n, nil
		}
	}
	return 0, v.problem("has to be %s, not %q", wanted, v.node.Value)
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// Bool reads true or false. A quoted one is text, and YAML's other spellings
// are refused.
func (v Value) Bool() (bool, *Problem) {
	if p := v.expect(yaml.ScalarNode, "true or false"); p != nil {
		return false, p
	}
	if v.node.ShortTag() == "!!bool" && (v.node.Value == "true" || v.node.Value == "false") {
		return v.node.Value == "true", nil
	}
	return false, v.problem("has to be true or false, not %q", v.node.Value)
}
