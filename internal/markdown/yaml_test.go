package markdown_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/markdown"
)

// stepKeys and gateKeys are the keys that the tests allow.
var (
	stepKeys = []string{"gates", "acks", "files", "reads", "after_landing"}
	gateKeys = []string{"run", "repo", "dir", "timeout"}
)

func say(p markdown.Problem) string {
	return fmt.Sprintf("%d: %s", p.Line, p.Message)
}

// parsed parses content that starts on line 10 of a file.
func parsed(t *testing.T, content string) markdown.Value {
	t.Helper()
	v, problem := markdown.ParseYAML(content, 10, "the block")
	if problem != nil {
		t.Fatalf("ParseYAML(%q): %s", content, say(*problem))
	}
	return v
}

// read reads every value of the content, and returns what it read and what was
// wrong. Each gate is text or a mapping, after_landing is a boolean, and every
// other value is a list of text.
func read(t *testing.T, content string) (values, problems []string) {
	t.Helper()
	report := func(found ...markdown.Problem) {
		for _, p := range found {
			problems = append(problems, say(p))
		}
	}
	text := func(name string, v markdown.Value) {
		s, p := v.Text()
		if p != nil {
			report(*p)
			return
		}
		values = append(values, fmt.Sprintf("%s=%q L%d", name, s, v.Line()))
	}
	entries, found := parsed(t, content).Mapping(stepKeys...)
	report(found...)
	for _, e := range entries {
		if e.Key == "after_landing" {
			b, p := e.Value.Bool()
			if p != nil {
				report(*p)
				continue
			}
			values = append(values, fmt.Sprintf("%s=%v L%d", e.Key, b, e.Line))
			continue
		}
		items, found := e.Value.List()
		report(found...)
		for _, item := range items {
			if e.Key != "gates" || !item.IsMapping() {
				text(e.Key, item)
				continue
			}
			fields, found := item.Mapping(gateKeys...)
			report(found...)
			for _, f := range fields {
				text(f.Key, f.Value)
			}
		}
	}
	return values, problems
}

func TestYAMLValuesAndProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		content  string
		values   []string
		problems []string
	}{
		{
			name:    "text is read as written",
			content: "files: [081, 0127, 0o17, 1.50, true, 2026-01-02, 'a: b', \"c\\td\", yes]\nacks:\n  - e\n",
			values: []string{
				`files="081" L10`, `files="0127" L10`, `files="0o17" L10`, `files="1.50" L10`, `files="true" L10`,
				`files="2026-01-02" L10`, `files="a: b" L10`, `files="c\td" L10`, `files="yes" L10`, `acks="e" L12`,
			},
		},
		{
			name:    "block text and gates of both shapes",
			content: "gates:\n  - make check\n  - run: |\n      a\n      b\n    repo: api\n",
			values:  []string{`gates="make check" L11`, `run="a\nb\n" L12`, `repo="api" L15`},
		},
		{
			name:    "an entry's line is its key's",
			content: "after_landing:\n  true\nacks:\n\n  - a\n",
			values:  []string{"after_landing=true L10", `acks="a" L14`},
		},
		{
			name:    "true",
			content: "after_landing: true\n",
			values:  []string{"after_landing=true L10"},
		},
		{
			name:    "false",
			content: "after_landing: false\n",
			values:  []string{"after_landing=false L10"},
		},
		{
			name:    "nothing",
			content: "",
		},
		{
			name:    "only comments",
			content: "# gates: x\n\n",
		},
		{
			name: "unknown keys",
			content: "gate: [x]\nAfterLanding: true\ncolour: red\n" +
				"gates:\n  - run: x\n    tiemout: 1s\n  - {rn: y}\n",
			values: []string{`run="x" L14`},
			problems: []string{
				`10: the block has an unknown key "gate"; did you mean "gates"?`,
				`11: the block has an unknown key "AfterLanding"; did you mean "after_landing"?`,
				`12: the block has an unknown key "colour"`,
				`15: an item of "gates" has an unknown key "tiemout"; did you mean "timeout"?`,
				`16: an item of "gates" has an unknown key "rn"; did you mean "run"?`,
			},
		},
		{
			name:    "repeated keys",
			content: "acks: [a]\n\"acks\": [b]\nnot: 1\nnot: 2\ngates:\n  - {run: x, run: y}\n",
			values:  []string{`acks="a" L10`, `run="x" L15`},
			problems: []string{
				`11: the block has the key "acks" twice, first at line 10`,
				`12: the block has an unknown key "not"`,
				`13: the block has the key "not" twice, first at line 12`,
				`15: an item of "gates" has the key "run" twice, first at line 15`,
			},
		},
		{
			name:    "no value",
			content: "acks:\nfiles: ~\nreads: [a, null, ]\ngates:\n  -\n  - run: Null\n",
			values:  []string{`reads="a" L12`},
			problems: []string{
				`10: "acks" has no value`,
				`11: "files" has no value`,
				`12: an item of "reads" has no value`,
				`14: an item of "gates" has no value`,
				`15: "run" has no value`,
			},
		},
		{
			name: "wrong types",
			content: "acks: one\nfiles: {a: 1}\nreads:\n  - [b]\n  - {c: 1}\n" +
				"gates:\n  - run: [-f, x]\n  - [y]\n",
			problems: []string{
				`10: "acks" has to be a list, not "one"`,
				`11: "files" has to be a list, not a mapping`,
				`13: an item of "reads" has to be text, not a list`,
				`14: an item of "reads" has to be text, not a mapping`,
				`16: "run" has to be text, not a list`,
				`17: an item of "gates" has to be text, not a list`,
			},
		},
		{
			name:     "yes is no boolean",
			content:  "after_landing: yes\n",
			problems: []string{`10: "after_landing" has to be true or false, not "yes"`},
		},
		{
			name:     "True is no boolean",
			content:  "after_landing: True\n",
			problems: []string{`10: "after_landing" has to be true or false, not "True"`},
		},
		{
			name:     "quoted true is text",
			content:  "after_landing: 'true'\n",
			problems: []string{`10: "after_landing" has to be true or false, not "true"`},
		},
		{
			name:     "a list is no boolean",
			content:  "after_landing: []\n",
			problems: []string{`10: "after_landing" has to be true or false, not a list`},
		},
		{
			name:     "a list for a mapping",
			content:  "- gates\n",
			problems: []string{`10: the block has to be a mapping, not a list`},
		},
		{
			name:     "null for a mapping",
			content:  "\n~\n",
			problems: []string{`11: the block has to be a mapping, not empty`},
		},
		{
			name:    "a key that is no text",
			content: "[gates]: 1\n? {a: 1}\n: 2\n",
			problems: []string{
				`10: a key of the block has to be text, not a list`,
				`11: a key of the block has to be text, not a mapping`,
			},
		},
		{
			name: "tags",
			// YAML reads each of these without its !, and nothing on the node of
			// a lone ! shows that it was there.
			content: "gates:\n  - run: ! grep -q x\n  - ! make\n  - run: !\n      make\nacks: [é, ! b]\nfiles: !!str [c]\nreads: !x d\nafter_landing: !!bool true\n",
			values:  []string{`acks="é" L15`},
			problems: []string{
				`11: "run" has a YAML tag, which is not supported; quote a value that starts with !`,
				`12: an item of "gates" has a YAML tag, which is not supported; quote a value that starts with !`,
				`13: "run" has a YAML tag, which is not supported; quote a value that starts with !`,
				`15: an item of "acks" has a YAML tag, which is not supported; quote a value that starts with !`,
				`16: "files" has a YAML tag, which is not supported; quote a value that starts with !`,
				`17: "reads" has a YAML tag, which is not supported; quote a value that starts with !`,
				`18: "after_landing" has a YAML tag, which is not supported; quote a value that starts with !`,
			},
		},
		{
			name:    "tags on lists and mappings",
			content: "acks: !x\n  - a\nfiles: !!set\n  ? b\nreads: ! [c]\ngates:\n  - ! {run: d}\n",
			problems: []string{
				`10: "acks" has a YAML tag, which is not supported; quote a value that starts with !`,
				`12: "files" has a YAML tag, which is not supported; quote a value that starts with !`,
				`14: "reads" has a YAML tag, which is not supported; quote a value that starts with !`,
				`16: an item of "gates" has a YAML tag, which is not supported; quote a value that starts with !`,
			},
		},
		{
			name:    "a tagged null key",
			content: "!!null gates: [x]\n~: 1\ngates:\n  - ! run: y\n",
			problems: []string{
				`10: a key of the block has a YAML tag, which is not supported; quote a value that starts with !`,
				`11: the block has an unknown key "~"`,
				`13: a key of an item of "gates" has a YAML tag, which is not supported; quote a value that starts with !`,
			},
		},
		{
			// The block's own content can start with a byte order mark.
			name:     "a tag after a byte order mark",
			content:  "\ufeffacks: [! d]\n",
			problems: []string{`10: an item of "acks" has a YAML tag, which is not supported; quote a value that starts with !`},
		},
		{
			// YAML also ends a line at U+2028, which the file does not.
			name:     "a tag after a line separator",
			content:  "# a\u2028# b\u0085# c\u2029\nacks: [! d]\n",
			problems: []string{`11: an item of "acks" has a YAML tag, which is not supported; quote a value that starts with !`},
		},
		{
			name:    "anchors and aliases",
			content: "acks: &x [a]\nfiles: *x\nreads: [&y b, *y]\n",
			problems: []string{
				`10: "acks" has a YAML anchor, which is not supported; quote a value that starts with &`,
				`11: "files" is a YAML alias, which is not supported; quote a value that starts with *`,
				`12: an item of "reads" has a YAML anchor, which is not supported; quote a value that starts with &`,
				`12: an item of "reads" is a YAML alias, which is not supported; quote a value that starts with *`,
			},
		},
		{
			name:     "a merge key",
			content:  "<<: {acks: [a]}\n",
			problems: []string{`10: the block has an unknown key "<<"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			values, problems := read(t, tt.content)
			if !slices.Equal(values, tt.values) {
				t.Errorf("values %q\nwant   %q", values, tt.values)
			}
			if !slices.Equal(problems, tt.problems) {
				t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(problems, "\n"), strings.Join(tt.problems, "\n"))
			}
		})
	}
}

// The line of each syntax error is the one after the last cut of the content
// that does not fail as the whole of it does. The parser's own number is wrong
// for most of these.
func TestYAMLSyntaxErrorsNameTheirLine(t *testing.T) {
	t.Parallel()

	const lines = "a: 1\nb: 2\nc: 3\n"
	tests := []struct {
		name    string
		content string
		line    int
		message string
		later   bool
	}{
		{
			name:    "two colons",
			content: lines + "d: e: f\n",
			line:    4,
			message: "mapping values are not allowed in this context",
		},
		{
			name:    "a tab",
			content: lines + "\td: 1\ne: 2\n",
			line:    4,
			message: "found a tab character that violates indentation",
		},
		{
			name:    "a list item",
			content: lines + "- d\ne: 1\n",
			line:    4,
			message: "did not find expected key",
		},
		{
			name:    "no colon",
			content: lines + "d\ne: 1\n",
			line:    4,
			message: "could not find expected ':'",
		},
		{
			name:    "a reserved character",
			content: lines + "@d: 1\n",
			line:    4,
			message: "found character that cannot start any token",
		},
		{
			name:    "an open quote",
			content: lines + "d: 'x\ne: 1\n",
			line:    4,
			message: "found unexpected end of stream",
		},
		{
			name:    "an open bracket",
			content: lines + "d: [x\ne: 1\n",
			line:    4,
			message: "did not find expected ',' or ']'",
		},
		{
			name:    "an unknown alias",
			content: lines + "d: *q\ne: 1\n",
			line:    4,
			message: "unknown anchor 'q' referenced",
		},
		{
			name:    "a bad escape",
			content: lines + "d: \"\\q\"\ne: 1\n",
			line:    4,
			message: "found unknown escape character",
		},
		{
			name:    "on the first line",
			content: "a: b: c\nd: 1\n",
			line:    1,
			message: "mapping values are not allowed in this context",
		},
		{
			name:    "a nested indent",
			content: "gates:\n  - run: a\n    repo: b\n   dir: c\n",
			line:    4,
			message: "did not find expected '-' indicator",
		},
		{
			// The first line alone fails the same way, and the second does not.
			name:    "after a quote over two lines",
			content: "a: 'x\n  y'\nb: 'z\n",
			line:    3,
			message: "found unexpected end of stream",
		},
		{
			// The first line alone fails in another way.
			name:    "inside a list over two lines",
			content: "a: [x,\n  \"\\q\"]\n",
			line:    2,
			message: "found unknown escape character",
		},
		{
			// Cut at the first line it fails this way too, and at the second it
			// does not.
			name:    "a quote over two lines, far above the end",
			content: "a: 'x\n  y'\nb: 'z\n" + strings.Repeat("e\n", 5),
			line:    3,
			message: "found unexpected end of stream",
		},
		{
			name:    "a quote hundreds of lines above the end",
			content: lines + "d: 'x\n" + strings.Repeat("e\n", 1000),
			line:    4,
			message: "found unexpected end of stream",
		},
		{
			name:    "a quote far above the end",
			content: lines + "d: 'x\n" + strings.Repeat("e\n", 40),
			line:    4,
			message: "found unexpected end of stream",
		},
		{
			name:    "after a document end",
			content: "a: 1\n...\nb: 2\n",
			line:    3,
			message: "did not find expected <document start>",
			later:   true,
		},
		{
			name:    "no line ending",
			content: "a: 1\nb: [",
			line:    2,
			message: "did not find expected node content",
		},
		{
			name:    "in the second document",
			content: "a: 1\n--- \nb: [\n",
			line:    3,
			message: "did not find expected node content",
			later:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, problem := markdown.ParseYAML(tt.content, 10, "the block")
			if problem == nil {
				t.Fatal("no problem")
			}
			want := markdown.Problem{Line: 9 + tt.line, Message: "the block is not valid YAML: " + tt.message}
			if problem.Line != want.Line || problem.Message != want.Message || (problem.First != nil) != tt.later {
				t.Errorf("got  %s\nwant %s", say(*problem), say(want))
			}
		})
	}
}

// The decoder would return the first document and drop the rest.
func TestASecondYAMLDocumentIsRefused(t *testing.T) {
	t.Parallel()

	_, problem := markdown.ParseYAML("acks: [a]\n--- \ngates: [x]\n", 10, "the block")
	if problem == nil || problem.Line != 11 || problem.Message != "the block holds a second YAML document" || problem.First == nil {
		t.Errorf("problem %+v", problem)
	}
}

// The first document is what says whose front matter it is.
func TestKeysOfTheFirstDocument(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "raw keys",
			content: "a: 1\n!!str b: 2\n[c]: 3\na:\n",
			want:    "a@10 b@11 a@13",
		},
		{
			name:    "a second document",
			content: "a: 1\n--- # c\nb: 2\n",
			want:    "a@10",
		},
		{
			name:    "after a document end",
			content: "a: 1\n...\nb: 2\n",
			want:    "a@10",
		},
		{
			name:    "the marker is the failing line",
			content: "a: 1\n... x\n",
			want:    "a@10",
		},
		{
			name:    "after a marker with text",
			content: "a: 1\n--- b: [\n",
			want:    "",
		},
		{
			name:    "a syntax error",
			content: "a: 1\nb\n",
			want:    "",
		},
		{
			name:    "a mapping that ends by itself",
			content: "  a: 1\nb: 2\n",
			want:    "",
		},
		{
			name:    "a list",
			content: "- a\n",
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v, problem := markdown.ParseYAML(tt.content, 10, "the block")
			// With a problem the value holds nothing, and only the problem has
			// the first document.
			if problem != nil {
				if len(v.Keys()) > 0 || v.IsMapping() {
					t.Errorf("a value with a problem has keys %v", v.Keys())
				}
				if problem.First != nil {
					v = *problem.First
				}
			}
			var got []string
			for _, k := range v.Keys() {
				got = append(got, fmt.Sprintf("%s@%d", k.Name, k.Line))
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("keys %q, want %q", got, tt.want)
			}
		})
	}
}

// A fenced block's content starts on the line after its fence.
func TestYAMLOfAFencedBlock(t *testing.T) {
	t.Parallel()

	const src = "---\r\nratchet: 1\r\n---\r\n\r\n## Step\r\n\r\n```ratchet\r\ngates:\r\n  - run: a\r\n    repo: b\r\n   dir: c\r\n```\r\n"
	block := markdown.Parse([]byte(src)).Blocks[1]
	_, problem := markdown.ParseYAML(block.Content(), block.Line+1, "the step block")
	// The fourth line of the block is line 11 of the file.
	if problem == nil || problem.Line != 11 {
		t.Errorf("problem %+v", problem)
	}
}

// A caller that drops the problem cannot take the content for empty.
func TestAValueThatDidNotParseReadsAsItsProblem(t *testing.T) {
	t.Parallel()

	for _, content := range []string{"a: [\n", "a: 1\n--- \nb: 2\n", "a: 1\n...\nb: 2\n"} {
		t.Run(content, func(t *testing.T) {
			t.Parallel()
			v, problem := markdown.ParseYAML(content, 10, "the block")
			want := *problem
			_, mapping := v.Mapping("a")
			_, list := v.List()
			_, text := v.Text()
			_, number := v.Int()
			_, truth := v.Bool()
			if len(mapping) != 1 || mapping[0] != want || len(list) != 1 || list[0] != want ||
				text == nil || *text != want || number == nil || *number != want || truth == nil || *truth != want {
				t.Errorf("problem %+v, read as %v %v %v %v %v", want, mapping, list, text, number, truth)
			}
		})
	}
}

func TestNearMiss(t *testing.T) {
	t.Parallel()

	// The first of two as near wins.
	if got, _ := markdown.NearMiss("abx", []string{"abc", "abd"}); got != "abc" {
		t.Errorf("NearMiss(abx) = %q, want abc", got)
	}

	known := []string{"ratchet", "plan", "repos", "gates", "priority", "depends_on", "group"}
	tests := []struct {
		key  string
		want string
	}{
		{
			key:  "Priority",
			want: "priority",
		},
		{
			key:  "DependsOn",
			want: "depends_on",
		},
		{
			key:  "depends-on",
			want: "depends_on",
		},
		{
			key:  "Depends On",
			want: "depends_on",
		},
		{
			key:  "gate",
			want: "gates",
		},
		{
			key:  "ratchett",
			want: "ratchet",
		},
		{
			key:  "rtachet",
			want: "ratchet",
		},
		{
			key:  "date",
			want: "gates",
		},
		{
			key:  "lang",
			want: "plan",
		},
		{
			key:  "colour",
			want: "",
		},
		{
			key:  "title",
			want: "",
		},
		{
			key:  "ratch",
			want: "ratchet",
		},
		{
			key:  "ratc",
			want: "",
		},
		// The nearest wins over an earlier one.
		{
			key:  "groups",
			want: "group",
		},
		{
			key:  "pates",
			want: "gates",
		},
		{
			key:  "rlan",
			want: "plan",
		},
		{
			key:  "éépos",
			want: "repos",
		},
		{
			key:  "ééépos",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			t.Parallel()
			got, ok := markdown.NearMiss(tt.key, known)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("NearMiss(%q) = %q, %v, want %q", tt.key, got, ok, tt.want)
			}
		})
	}
}

// A swap of two neighboring characters is one edit, and one character of a
// pair out of place is not a swap.
func TestASwapIsOneEdit(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		key   string
		known string
		near  bool
	}{
		{
			key:   "gtaes",
			known: "gates",
			near:  true,
		},
		{
			key:   "ab",
			known: "ba",
			near:  true,
		},
		{
			key:   "ratchte",
			known: "ratchet",
			near:  true,
		},
		{
			key:   "xa",
			known: "ay",
			near:  false,
		},
		{
			key:   "artchte",
			known: "ratchet",
			near:  false,
		},
	} {
		if _, near := markdown.NearMissWithin(tt.key, []string{tt.known}, 1); near != tt.near {
			t.Errorf("%q within one edit of %q: %v", tt.key, tt.known, near)
		}
	}
}
