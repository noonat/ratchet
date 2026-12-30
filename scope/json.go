package scope

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/noonat/ratchet/internal/errors"
)

// A settings file is not decoded into structs, because encoding/json matches
// keys without their case, lets a repeated key replace the first, and replaces
// bytes that are not UTF-8. The file is read into nodes that keep every key and
// its line instead.

// jsonKind is the type of a JSON value, as a message names it.
type jsonKind string

const (
	jsonKindObject jsonKind = "an object"
	jsonKindList   jsonKind = "a list"
	jsonKindString jsonKind = "a string"
	jsonKindNumber jsonKind = "a number"
	jsonKindBool   jsonKind = "true or false"
	jsonKindNull   jsonKind = "null"
)

// node is one JSON value.
type node struct {
	kind jsonKind
	line int
	// members are an object's, in order, repeated keys included.
	members []member
	items   []*node
	// text is a string's value, or a number as it is written.
	text    string
	boolean bool
}

type member struct {
	key   string
	line  int
	value *node
}

// lines finds the line of an offset in a file.
type lines []int

func linesOf(content []byte) lines {
	var ends lines
	for i, c := range content {
		if c == '\n' {
			ends = append(ends, i)
		}
	}
	return ends
}

// at returns the line, from 1, of the byte at the offset. A newline is on the
// line that it ends.
func (l lines) at(offset int) int {
	i, _ := slices.BinarySearch(l, offset)
	return i + 1
}

// parseJSON reads content that is one JSON value and nothing else.
// The root is nil when the content is not one JSON value. With a root, the
// problems are those of its strings.
func parseJSON(content []byte) (*node, []Problem, error) {
	ends := linesOf(content)
	if !utf8.Valid(content) {
		for i := 0; ; {
			r, size := utf8.DecodeRune(content[i:])
			if r == utf8.RuneError && size == 1 {
				return nil, []Problem{{Line: ends.at(i), Message: "the line is not valid UTF-8 text"}}, nil
			}
			i += size
		}
	}
	if bytes.HasPrefix(content, []byte("\ufeff")) {
		return nil, []Problem{{Line: 1, Message: "the file starts with a byte order mark; save it as UTF-8 without one"}}, nil
	}
	// This checks the whole input, trailing data and the depth of nesting
	// included, so the walk below cannot fail or recurse without a bound.
	var whole json.RawMessage
	if err := json.Unmarshal(content, &whole); err != nil {
		var syntax *json.SyntaxError
		if !errors.As(err, &syntax) {
			return nil, nil, errors.Wrap(err, "parsing JSON")
		}
		offset := max(int(syntax.Offset)-1, 0)
		return nil, []Problem{{Line: ends.at(offset), Message: "the file is not valid JSON: " + syntax.Error()}}, nil
	}

	w := walker{content: content, decoder: json.NewDecoder(bytes.NewReader(content)), ends: ends}
	w.decoder.UseNumber()
	root, err := w.value()
	if err != nil {
		return nil, nil, err
	}
	return root, w.problems, nil
}

type walker struct {
	content []byte
	decoder *json.Decoder
	ends    lines
	// problems are the strings that cannot be used.
	problems []Problem
}

// token returns the next token and the line it is on. A token holds no line
// break, so the line of its last byte is its line.
func (w *walker) token() (json.Token, int, error) {
	start := w.decoder.InputOffset()
	token, err := w.decoder.Token()
	if err != nil {
		return nil, 0, errors.Wrap(err, "parsing JSON")
	}
	end := w.decoder.InputOffset()
	line := w.ends.at(int(end) - 1)
	// No path or name can hold NUL, and half a surrogate pair is no character.
	// The decoder puts U+FFFD for the half, so the escapes are read as written.
	if s, ok := token.(string); ok && (strings.ContainsRune(s, 0) || halfSurrogate(w.content[start:end])) {
		w.problems = append(w.problems, Problem{Line: line, Message: "a string holds NUL or half of a surrogate pair"})
	}
	return token, line, nil
}

// halfSurrogate reports a \u escape of one half of a surrogate pair without the
// other, in the source of a string that is valid JSON.
func halfSurrogate(source []byte) bool {
	// escaped returns the code of the \u escape at i, or -1.
	escaped := func(i int) rune {
		if i+6 > len(source) || source[i] != '\\' || source[i+1] != 'u' {
			return -1
		}
		code, err := strconv.ParseUint(string(source[i+2:i+6]), 16, 16)
		if err != nil {
			return -1
		}
		return rune(code)
	}
	for i := 0; i < len(source); i++ {
		if source[i] != '\\' {
			continue
		}
		code := escaped(i)
		if !utf16.IsSurrogate(code) {
			// The next byte is part of this escape, a backslash included.
			i++
			continue
		}
		if utf16.DecodeRune(code, escaped(i+6)) == utf8.RuneError {
			return true
		}
		i += 11
	}
	return false
}

func (w *walker) value() (*node, error) {
	token, line, err := w.token()
	if err != nil {
		return nil, err
	}
	n := &node{line: line, kind: jsonKindNull}
	switch t := token.(type) {
	case string:
		n.kind, n.text = jsonKindString, t
	case json.Number:
		n.kind, n.text = jsonKindNumber, t.String()
	case bool:
		n.kind, n.boolean = jsonKindBool, t
	case json.Delim:
		if t == '{' {
			n.kind = jsonKindObject
		} else {
			n.kind = jsonKindList
		}
		for w.decoder.More() {
			if n.kind == jsonKindList {
				item, err := w.value()
				if err != nil {
					return nil, err
				}
				n.items = append(n.items, item)
				continue
			}
			key, keyLine, err := w.token()
			if err != nil {
				return nil, err
			}
			value, err := w.value()
			if err != nil {
				return nil, err
			}
			name, _ := key.(string)
			n.members = append(n.members, member{key: name, line: keyLine, value: value})
		}
		// The closing bracket.
		if _, _, err := w.token(); err != nil {
			return nil, err
		}
	}
	return n, nil
}
