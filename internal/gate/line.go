package gate

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLineBytes is how many bytes of output one delivered line holds. A longer line is
// split (GATE-4).
const maxLineBytes = 256 * 1024

// Stream says where a line of a gate's output came from. Its values are tags
// in the gate log (GATE-16).
type Stream string

const (
	// StreamOut identifies standard output from a command.
	StreamOut Stream = "out"
	// StreamErr identifies standard error from a command.
	StreamErr Stream = "err"
	// StreamRatchet identifies narration from Ratchet.
	StreamRatchet Stream = "ratchet"
)

// Line is one line of a gate's output, or of Ratchet's own narration.
type Line struct {
	// Command is the command's number in the gate, from 1, and 0 for narration.
	Command int
	// Stream identifies the source of the line.
	Stream Stream
	// Text has no line ending. It is safe to write to a terminal: what could
	// control one is escaped, except the sequences that set colors.
	Text string
}

// splitter cuts one stream of a command into lines. A line ends at a line feed,
// at a carriage return, which a progress bar writes in place of one, at maxLineBytes
// bytes, or when the command ends.
type splitter struct {
	line []byte
	// afterCR is set when the last line ended at a carriage return, so that the
	// line feed of a CRLF ends no line of its own.
	afterCR bool
	// split is set while line holds the rest of a line that was split.
	split bool
	// emit must not keep raw.
	emit func(raw []byte, continued bool)
}

func (s *splitter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if s.afterCR {
			s.afterCR = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		end := bytes.IndexAny(p, "\r\n")
		if end < 0 {
			s.add(p)
			break
		}
		s.add(p[:end])
		s.emit(s.line, s.split)
		s.line, s.split, s.afterCR = s.line[:0], false, p[end] == '\r'
		p = p[end+1:]
	}
	return n, nil
}

// add appends to the line, and emits what is over maxLineBytes.
func (s *splitter) add(p []byte) {
	s.line = append(s.line, p...)
	for len(s.line) > maxLineBytes {
		at := runeStart(s.line, maxLineBytes)
		s.emit(s.line[:at], s.split)
		s.line = append(s.line[:0], s.line[at:]...)
		s.split = true
	}
}

// flush emits a last line that has no ending.
func (s *splitter) flush() {
	if len(s.line) > 0 {
		s.emit(s.line, s.split)
		s.line, s.split = s.line[:0], false
	}
}

// runeStart returns the start of the character that holds the byte at i, or i
// when the bytes there are not UTF-8.
func runeStart[T string | []byte](p T, i int) int {
	for at := i; at > 0 && at > i-utf8.UTFMax; at-- {
		if utf8.RuneStart(p[at]) {
			return at
		}
	}
	return i
}

// colorSequence matches the sequence that sets the colors and weight of a
// terminal's text. It does nothing else to the terminal.
var colorSequence = regexp.MustCompile(`^\x1b\[[0-9;:]{0,32}m`)

var everyColorSequence = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

const colorResetSuffix = "\x1b[0m"

// clean returns a command's output as text that cannot control a terminal. A
// control character, a bidirectional control, a line or paragraph separator and
// a byte that is not UTF-8 are written as escapes (AGC-12). Tabs and color
// sequences are kept, and a line with colors ends by resetting them, so that
// they do not reach the next line.
func clean(raw []byte) string {
	var b strings.Builder
	colored := false
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRune(raw[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, raw[i])
		case r == '\t':
			b.WriteByte('\t')
		case r == '\x1b':
			if sequence := colorSequence.Find(raw[i:]); sequence != nil {
				b.Write(sequence)
				colored, size = true, len(sequence)
				break
			}
			b.WriteString(`\x1b`)
		case unsafeRune(r) && r < utf8.RuneSelf:
			fmt.Fprintf(&b, `\x%02x`, r)
		case unsafeRune(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	if colored && !strings.HasSuffix(b.String(), colorResetSuffix) {
		b.WriteString(colorResetSuffix)
	}
	return b.String()
}

// unsafeRune reports a character that changes how a terminal shows what is
// around it.
func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}
