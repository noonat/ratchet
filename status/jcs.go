package status

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/noonat/ratchet/internal/errors"
)

// canonical encodes a value as RFC 8785 says. It takes only the types that the
// canonical forms of STA-9 hold: map[string]any, []any, string, int64, bool and
// nil.
func canonical(value any) ([]byte, error) {
	var out bytes.Buffer
	if err := encode(&out, value); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// exactInt bounds the whole numbers that a float64 holds with none left out.
const exactInt = 1 << 53

func encode(out *bytes.Buffer, value any) error {
	switch v := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		out.WriteString(strconv.FormatBool(v))
	case int64:
		// A larger one would be rounded by a reader that holds it as a float64.
		// RFC 8785 prints 2^53 itself, which markdown.Tree does not return as a
		// number, since 2^53+1 rounds to it.
		if v < -exactInt || v > exactInt {
			return errors.New(fmt.Sprintf("%d has no exact JSON number", v))
		}
		out.WriteString(strconv.FormatInt(v, 10))
	case string:
		return encodeString(out, v)
	case []any:
		out.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := encode(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		return encodeObject(out, v)
	default:
		return errors.New(fmt.Sprintf("a %T has no canonical form", value))
	}
	return nil
}

func encodeObject(out *bytes.Buffer, object map[string]any) error {
	// Keys are in the order of their UTF-16 code units, which is not that of
	// their bytes above U+FFFF.
	keys := slices.SortedFunc(maps.Keys(object), func(a, b string) int {
		return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
	})
	out.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := encodeString(out, key); err != nil {
			return err
		}
		out.WriteByte(':')
		if err := encode(out, object[key]); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

// escapes are the characters that have a short escape.
var escapes = map[rune]string{
	'\b': `\b`, '\t': `\t`, '\n': `\n`, '\f': `\f`, '\r': `\r`, '"': `\"`, '\\': `\\`,
}

func encodeString(out *bytes.Buffer, s string) error {
	// RFC 8785 requires the refusal. Parse refuses a plan with such text, so
	// only another caller of the encoder could meet it.
	if !utf8.ValidString(s) {
		return errors.New(fmt.Sprintf("%q is not valid UTF-8", s))
	}
	out.WriteByte('"')
	for _, r := range s {
		switch escape, short := escapes[r]; {
		case short:
			out.WriteString(escape)
		case r < 0x20:
			fmt.Fprintf(out, `\u%04x`, r)
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
	return nil
}
