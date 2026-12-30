package status_test

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/noonat/ratchet/status"
)

func canonical(t *testing.T, value any) string {
	t.Helper()
	got, err := status.Canonical(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// The sample of RFC 8785, section 3.2.2, without its "numbers" member, which
// holds numbers that are not whole. The bytes are those that section 3.2.4
// prints, with the same member cut out.
func TestTheRFCsSampleOfLiteralsAndStrings(t *testing.T) {
	t.Parallel()

	var sample map[string]any
	const input = `{"string": "\u20ac$\u000F\u000aA'\u0042\u0022\u005c\\\"\/", "literals": [null, true, false]}`
	if err := json.Unmarshal([]byte(input), &sample); err != nil {
		t.Fatal(err)
	}
	printed, err := hex.DecodeString(strings.ReplaceAll(""+
		"7b 22 6c 69 74 65 72 61 6c 73 22 3a 5b 6e 75 6c 6c 2c 74 72 "+
		"75 65 2c 66 61 6c 73 65 5d 2c 22 6e 75 6d 62 65 72 73 22 3a "+
		"5b 33 33 33 33 33 33 33 33 33 2e 33 33 33 33 33 33 33 2c 31 "+
		"65 2b 33 30 2c 34 2e 35 2c 30 2e 30 30 32 2c 31 65 2d 32 37 "+
		"5d 2c 22 73 74 72 69 6e 67 22 3a 22 e2 82 ac 24 5c 75 30 30 "+
		"30 66 5c 6e 41 27 42 5c 22 5c 5c 5c 5c 5c 22 2f 22 7d", " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	headPrefix, rest, _ := strings.Cut(string(printed), `"numbers":`)
	_, tailSuffix, _ := strings.Cut(rest, `],`)
	if got, want := canonical(t, sample), headPrefix+tailSuffix; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The test data of RFC 8785, section 3.2.3, in the order it says the values
// come out in.
func TestTheRFCsOrderOfKeys(t *testing.T) {
	t.Parallel()

	var sample map[string]any
	const input = `{
		"\u20ac": "Euro Sign",
		"\r": "Carriage Return",
		"\ufb33": "Hebrew Letter Dalet With Dagesh",
		"1": "One",
		"\ud83d\ude00": "Emoji: Grinning Face",
		"\u0080": "Control",
		"\u00f6": "Latin Small Letter O With Diaeresis"
	}`
	if err := json.Unmarshal([]byte(input), &sample); err != nil {
		t.Fatal(err)
	}
	want := "{" +
		`"\r":"Carriage Return",` +
		`"1":"One",` +
		"\"\u0080\":\"Control\"," +
		"\"\u00f6\":\"Latin Small Letter O With Diaeresis\"," +
		"\"\u20ac\":\"Euro Sign\"," +
		"\"\U0001f600\":\"Emoji: Grinning Face\"," +
		"\"\ufb33\":\"Hebrew Letter Dalet With Dagesh\"" +
		"}"
	if got := canonical(t, sample); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The whole numbers of RFC 8785, appendix B, within the range that is exact.
// Its minus zero is a float, which a whole number cannot be.
func TestTheRFCsWholeNumbers(t *testing.T) {
	t.Parallel()

	got := canonical(t, []any{int64(0), int64(9007199254740992), int64(-9007199254740992)})
	if want := "[0,9007199254740992,-9007199254740992]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Each character below U+0020 has the escape that section 3.2.2.2 gives, and
// no other character but the quote and the backslash has one.
func TestEscapes(t *testing.T) {
	t.Parallel()

	got := canonical(t, "\x00\x01\b\t\n\x0b\f\r\x1f \x7f<>&/\u2028é\"\\")
	want := `"\u0000\u0001\b\t\n\u000b\f\r\u001f ` + "\x7f<>&/\u2028é" + `\"\\"`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Keys are sorted at every level, and a list keeps its order.
func TestNestedValues(t *testing.T) {
	t.Parallel()

	got := canonical(t, []any{map[string]any{"b": []any{}, "a": map[string]any{"d": nil, "c": map[string]any{}}}, "z", "a", "aa"})
	if want := `[{"a":{"c":{},"d":null},"b":[]},"z","a","aa"]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestValuesWithNoCanonicalForm(t *testing.T) {
	t.Parallel()

	for name, value := range map[string]any{
		"a float":             1.5,
		"another int type":    1,
		"above the range":     int64(9007199254740993),
		"below the range":     int64(-9007199254740993),
		"bytes that are bad":  "a\xff",
		"a bad key":           map[string]any{"\xff": nil},
		"a float in a list":   []any{1.5},
		"a float in a member": map[string]any{"a": 1.5},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, err := status.Canonical(value); err == nil || got != nil {
				t.Errorf("%s, %v", got, err)
			}
		})
	}
}
