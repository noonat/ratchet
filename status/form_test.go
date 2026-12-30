package status_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

func forms(t *testing.T, content string) (contract, text string) {
	t.Helper()
	p, _ := parse(t, content)
	c, x, err := status.Forms(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(c), string(x)
}

// Each case is a plan's body and the blocks of its text's canonical form.
func TestTheTextForm(t *testing.T) {
	t.Parallel()

	type object map[string]any
	text := func(value string) object {
		return object{"kind": "text", "text": value}
	}
	paragraph := func(depth int, nodes ...object) object {
		return object{"depth": depth, "kind": "paragraph", "inline": nodes}
	}
	listItem := func(depth int, todo bool, nodes ...object) object {
		if nodes == nil {
			nodes = []object{}
		}
		return object{"depth": depth, "kind": "item", "todo": todo, "inline": nodes}
	}
	heading := func(level int, title string) object {
		return object{"depth": 0, "kind": "heading", "level": level, "inline": []object{text(title)}}
	}
	link := func(target, title string, children ...object) object {
		return object{"kind": "link", "target": target, "title": title, "children": children}
	}
	code := func(depth int, info, value string) object {
		return object{"depth": depth, "kind": "code", "info": info, "text": value}
	}
	step := func(value object) object {
		return object{"depth": 0, "kind": "step", "value": value}
	}
	bullets := object{"depth": 0, "kind": "list", "ordered": false}
	const stepped = "## S\n\n- [ ] a\n\n"
	steppedThen := func(more ...object) []object {
		return append([]object{
			heading(2, "S"),
			bullets,
			listItem(0, true, text("a")),
		}, more...)
	}

	tests := []struct {
		name string
		body string
		want []object
	}{
		{
			name: "nothing",
			body: "",
			want: []object{},
		},
		{
			name: "setext headings",
			body: "One\n===\n\nTwo\nlines\n---\n",
			want: []object{
				heading(1, "One"),
				heading(2, "Two lines"),
			},
		},
		{
			name: "a soft and two hard breaks",
			body: "a\nb  \nc\\\nd\n",
			want: []object{
				paragraph(0, text("a b c d")),
			},
		},
		{
			name: "space at the ends",
			body: "&#32;*x*&#32;\n",
			want: []object{
				paragraph(0, object{"kind": "emphasis", "children": []object{text("x")}}),
			},
		},
		{
			name: "space at the ends of text",
			body: "&#32;a&#32;\n",
			want: []object{
				paragraph(0, text("a")),
			},
		},
		{
			name: "space in a link",
			body: "[&#32;a&#32;](u)\n",
			want: []object{
				paragraph(0, link("u", "", text(" a "))),
			},
		},
		{
			name: "white space",
			body: "a &nbsp;\t b`c&#32;  d` [e](u \"f   g\") ![h   i](v \"j\tk\")\n",
			want: []object{
				paragraph(
					0,
					text("a b"),
					object{"kind": "code", "text": "c&#32; d"},
					text(" "),
					link("u", "f g", text("e")),
					text(" "),
					object{"kind": "image", "alt": "h i", "target": "v", "title": "j k"},
				),
			},
		},
		{
			name: "NFC",
			body: "e\u0301`e\u0301`[x](e\u0301 \"e\u0301\")![e\u0301](v)<a t=\"e\u0301\">\n",
			want: []object{
				paragraph(
					0,
					text("\u00e9"),
					object{"kind": "code", "text": "\u00e9"},
					link("e\u0301", "\u00e9", text("x")),
					object{"kind": "image", "alt": "\u00e9", "target": "v", "title": ""},
					object{"kind": "html", "source": "<a t=\"e\u0301\">"},
				),
			},
		},
		{
			name: "an escape",
			body: "\\*a\\*\n",
			want: []object{
				paragraph(0, text("*a*")),
			},
		},
		{
			name: "autolinks",
			body: "<a@b.com> <http://c.com/%41>\n",
			want: []object{
				paragraph(
					0,
					link("mailto:a@b.com", "", text("a@b.com")),
					text(" "),
					link("http://c.com/%41", "", text("http://c.com/%41")),
				),
			},
		},
		{
			name: "a target as written",
			body: "[a](<b c/é.md>)\n",
			want: []object{
				paragraph(0, link("b c/é.md", "", text("a"))),
			},
		},
		{
			name: "a reference link",
			body: "[a][r]\n\n[r]: u.md \"T\"\n",
			want: []object{
				paragraph(0, link("u.md", "T", text("a"))),
			},
		},
		{
			name: "an alt with markup",
			body: "![a *b* [c](d) `e`<br>\nf](v)\n",
			want: []object{
				paragraph(0, object{"kind": "image", "alt": "a b c e f", "target": "v", "title": ""}),
			},
		},
		{
			name: "a numbered list",
			body: "3) a\n4) b\n",
			want: []object{
				{"depth": 0, "kind": "list", "ordered": true, "start": 3},
				listItem(0, false, text("a")),
				listItem(0, false, text("b")),
			},
		},
		{
			name: "a table",
			body: "|a|b|c|d|\n|-|:-|:-:|-:|\n|`e`|\n",
			want: []object{
				{
					"kind":  "table",
					"depth": 0,
					"align": []string{"none", "left", "center", "right"},
					"rows": [][]any{
						{
							[]object{text("a")},
							[]object{text("b")},
							[]object{text("c")},
							[]object{text("d")},
						},
						{
							[]object{{"kind": "code", "text": "e"}},
							[]object{},
							[]object{},
							[]object{},
						},
					},
				},
			},
		},
		{
			name: "an item that starts with code",
			body: "- ```sh\n  a\n  ```\n\n  b\n",
			want: []object{
				bullets,
				listItem(0, false),
				code(1, "sh", "a\n"),
				paragraph(1, text("b")),
			},
		},
		{
			name: "code and HTML in a quote in a list",
			body: "- > ```\n  >  a\n  >\t\tb\n  > ```\n  > <p>\n  >  c\n",
			want: []object{
				bullets,
				listItem(0, false),
				{"depth": 1, "kind": "quote"},
				code(2, "", " a\n\tb\n"),
				{"depth": 2, "kind": "html", "source": "<p>\n c\n"},
			},
		},
		{
			name: "an empty fence",
			body: "```sh\n```\n",
			want: []object{
				code(0, "sh", ""),
			},
		},
		{
			name: "a fence with one empty line",
			body: "```sh\n\n```\n",
			want: []object{
				code(0, "sh", ""),
			},
		},
		{
			name: "a fence with two empty lines",
			body: "```sh\n\n\n```\n",
			want: []object{
				code(0, "sh", "\n\n"),
			},
		},
		{
			name: "a fence with one blank line",
			body: "```sh\n \n```\n",
			want: []object{
				code(0, "sh", " \n"),
			},
		},
		{
			name: "an indented fence",
			body: "  ```a&#32;b \\*\n  x\n   y\n  ```\n",
			want: []object{
				code(0, "a b *", "x\n y\n"),
			},
		},
		{
			name: "checkboxes that are not todos",
			body: "- [ ] a\n\n## S\n\n- [?] b\n- [ ] c\n> - [ ] d\n",
			want: []object{
				bullets,
				listItem(0, false, text("[ ] a")),
				heading(2, "S"),
				bullets,
				listItem(0, false, text("[?] b")),
				listItem(0, true, text("c")),
				{"depth": 0, "kind": "quote"},
				{"depth": 1, "kind": "list", "ordered": false},
				listItem(1, false, text("[ ] d")),
			},
		},
		{
			name: "todos with markup",
			body: "## S\n\n- [x] *a*\n- [-] `b` c\n",
			want: []object{
				heading(2, "S"),
				bullets,
				listItem(0, true, object{"kind": "emphasis", "children": []object{text("a")}}),
				listItem(0, true, object{"kind": "code", "text": "b"}, text(" c")),
			},
		},
		{
			name: "a todo whose mark is a link",
			body: "## S\n\n- [x] a\n\n[x]: u.md\n",
			want: []object{
				heading(2, "S"),
				bullets,
				listItem(0, true, text("a")),
			},
		},
		{
			name: "the Decisions sections",
			body: "## A\n\n## Decisions\n\nb\n\n- [ ] c\n\n```ratchet\n```\n\n### d\n\n## E\n\n## Decisions\n\nf\n\n## G\n",
			want: []object{
				heading(2, "A"),
				heading(2, "E"),
				heading(2, "G"),
			},
		},
		{
			name: "cells beyond the header",
			body: "| a |\n|---|\n| `b | c` d  \t e \\| f |g| |\n",
			want: []object{
				{
					"kind":  "table",
					"depth": 0,
					"align": []string{"none"},
					"rows": [][]any{
						{[]object{text("a")}},
						{[]object{text("`b")}, "c` d e \\| f|g"},
					},
				},
			},
		},
		{
			name: "cells beyond the header that end in pipes or hold nothing",
			body: "| a |\n|---|\n| b | c\\| |\n| d | |  |\n| e || f |\n",
			want: []object{
				{
					"kind":  "table",
					"depth": 0,
					"align": []string{"none"},
					"rows": [][]any{
						{[]object{text("a")}},
						{[]object{text("b")}, "c\\|"},
						{[]object{text("d")}},
						{[]object{text("e")}, "|f"},
					},
				},
			},
		},
		// A record heading over a fence that is not the record's ends nothing.
		{
			name: "a step titled Record",
			body: "## Record\n\n```sh\nx\n```\n\n- [ ] a\n\nb\n",
			want: []object{
				heading(2, "Record"),
				code(0, "sh", "x\n"),
				bullets,
				listItem(0, true, text("a")),
				paragraph(0, text("b")),
			},
		},
		{
			name: "a tag over two lines",
			body: "a <i b=\"c\"  \t\n  d=\"e\">\n",
			want: []object{
				paragraph(
					0,
					text("a "),
					object{"kind": "html", "source": "<i b=\"c\" d=\"e\">"},
				),
			},
		},
		{
			name: "blanks in an info string",
			body: "```sh  \t x\ny\n```\n",
			want: []object{
				code(0, "sh x", "y\n"),
			},
		},
		{
			name: "a Record heading with prose",
			body: "## Record\n\na\n",
			want: []object{
				heading(2, "Record"),
				paragraph(0, text("a")),
			},
		},
		{
			name: "a last heading that is not the record's",
			body: "a\n\n## Records\n",
			want: []object{
				paragraph(0, text("a")),
				heading(2, "Records"),
			},
		},
		{
			name: "a Record heading at the end",
			body: "a\n\n## Record\n",
			want: []object{
				paragraph(0, text("a")),
			},
		},
		{
			name: "a level-3 Record heading",
			body: "a\n\n### Record\n",
			want: []object{
				paragraph(0, text("a")),
				heading(3, "Record"),
			},
		},
		{
			name: "the record",
			body: "a\n\n## Record\n\n```ratchet-record\n```\n",
			want: []object{
				paragraph(0, text("a")),
			},
		},
		{
			name: "an empty block in a step",
			body: "## S\n\n```ratchet\n```\n\n- [ ] a\n",
			want: []object{
				heading(2, "S"),
				step(nil),
				bullets,
				listItem(0, true, text("a")),
			},
		},
		{
			name: "a block in prose",
			body: stepped + "## P\n\n```ratchet\nacks: [b]\n```\n",
			want: steppedThen(heading(2, "P"), step(object{"acks": []string{"b"}})),
		},
		{
			name: "a bad block in prose",
			body: stepped + "## P\n\n```ratchet\nack: [b]\n```\n",
			want: steppedThen(heading(2, "P"), step(object{"unreadable": "ack: [b]\n"})),
		},
		{
			name: "a misspelled block in prose",
			body: stepped + "## P\n\n```rachet\nacks: [b]\n```\n",
			want: steppedThen(heading(2, "P"), code(0, "rachet", "acks: [b]\n")),
		},
		{
			name: "a block above the first step",
			body: "```ratchet\nacks: [b]\n```\n\n" + stepped,
			want: append([]object{step(object{"unreadable": "acks: [b]\n"})}, steppedThen()...),
		},
		{
			name: "a block with no step in the plan",
			body: "## P\n\n```ratchet\nacks: [b]\n```\n",
			want: []object{
				heading(2, "P"),
				step(object{"unreadable": "acks: [b]\n"}),
			},
		},
		{
			name: "a step whose second block is the bad one",
			body: "## S\n\n```ratchet\nacks: [b]\n```\n\n```ratchet\nx: 1\n```\n\n- [ ] a\n",
			want: []object{
				heading(2, "S"),
				step(object{"unreadable": "acks: [b]\n"}),
				step(object{"unreadable": "x: 1\n"}),
				bullets,
				listItem(0, true, text("a")),
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, got := forms(t, frontPrefix+test.body)
			var expected bytes.Buffer
			encoder := json.NewEncoder(&expected)
			encoder.SetEscapeHTML(false)
			if err := encoder.Encode(object{"blocks": test.want}); err != nil {
				t.Fatal(err)
			}
			if want := strings.TrimSuffix(expected.String(), "\n"); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// Each case is a plan and its contract's canonical form.
func TestTheContractForm(t *testing.T) {
	t.Parallel()

	contract := func(front, steps string) string {
		return `{"front":` + front + `,"steps":[` + steps + `]}`
	}
	repos := `{"repos":["api"]}`
	blockOf := func(yaml string) string {
		return frontPrefix + section("S", yaml, " ")
	}
	gates := func(value string) string {
		return blockOf("gates:\n  - run: " + value)
	}
	run := func(value string) string {
		return contract(repos, `{"gates":[{"run":`+value+`}]}`)
	}

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "no key but the ones left out",
			content: "---\nratchet: 1\nplan: p-1234abcd\npriority: P0\ngroup: g\n---\n",
			want:    contract(`{}`, ""),
		},
		{
			name:    "no block",
			content: frontPrefix + section("S", "", " "),
			want:    contract(repos, "null"),
		},
		{
			name:    "an empty block",
			content: frontPrefix + "## S\n\n```ratchet\n# none\n```\n\n- [ ] a\n",
			want:    contract(repos, "null"),
		},
		{
			name:    "an empty mapping",
			content: blockOf("{}"),
			want:    contract(repos, "{}"),
		},
		{
			name:    "empty lists",
			content: blockOf("gates: []\nacks: []"),
			want:    contract(repos, `{"acks":[],"gates":[]}`),
		},
		{
			name:    "a gate as text",
			content: blockOf("gates: [make]"),
			want:    contract(repos, `{"gates":["make"]}`),
		},
		{
			name:    "a gate as a mapping",
			content: blockOf("gates: [{run: make}]"),
			want:    run(`"make"`),
		},
		{
			name:    "front gates as written",
			content: "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\ngates: [a, {run: b}]\ndepends_on: []\n---\n",
			want:    contract(`{"depends_on":[],"gates":["a",{"run":"b"}],"repos":["api"]}`, ""),
		},
		{
			name:    "a whole number",
			content: gates("87"),
			want:    run("87"),
		},
		{
			name:    "a negative number",
			content: gates("-87"),
			want:    run("-87"),
		},
		{
			name:    "quoted digits",
			content: gates(`"87"`),
			want:    run(`"87"`),
		},
		{
			name:    "a leading zero",
			content: gates("0127"),
			want:    run(`"0127"`),
		},
		{
			name:    "hexadecimal",
			content: gates("0x1F"),
			want:    run(`"0x1F"`),
		},
		{
			name:    "a plus",
			content: gates("+5"),
			want:    run(`"+5"`),
		},
		{
			name:    "minus zero",
			content: gates("-0"),
			want:    run(`"-0"`),
		},
		{
			name:    "separators",
			content: gates("1_000"),
			want:    run(`"1_000"`),
		},
		{
			name:    "a fraction",
			content: gates("1.50"),
			want:    run(`"1.50"`),
		},
		{
			name:    "a date",
			content: gates("2026-12-21"),
			want:    run(`"2026-12-21"`),
		},
		{
			name:    "the largest number",
			content: gates("9007199254740991"),
			want:    run("9007199254740991"),
		},
		{
			name:    "above it",
			content: gates("9007199254740992"),
			want:    run(`"9007199254740992"`),
		},
		{
			name:    "the smallest number",
			content: gates("-9007199254740991"),
			want:    run("-9007199254740991"),
		},
		{
			name:    "below it",
			content: gates("-9007199254740992"),
			want:    run(`"-9007199254740992"`),
		},
		{
			name:    "true",
			content: gates("true"),
			want:    run("true"),
		},
		{
			name:    "false",
			content: gates("false"),
			want:    run("false"),
		},
		{
			name:    "True",
			content: gates("True"),
			want:    run(`"True"`),
		},
		{
			name:    "a block scalar",
			content: blockOf("gates:\n  - run: |\n      a\n      b"),
			want:    run(`"a\nb\n"`),
		},
		{
			name:    "a bad block",
			content: frontPrefix + section("S", "gate: [x]\n  # kept", " ") + section("T", "acks: [a]", " "),
			want:    contract(repos, `{"unreadable":"gate: [x]\n  # kept\n"},{"acks":["a"]}`),
		},
		{
			name:    "two blocks in a step",
			content: frontPrefix + "## S\n\n```ratchet\nacks: [a]\n```\n\n```ratchet\nacks: [b]\n```\n\n- [ ] a\n",
			want:    contract(repos, `{"unreadable":"acks: [a]\nacks: [b]\n"}`),
		},
		{
			name:    "a misspelled fence",
			content: frontPrefix + "## S\n\n```rachet\nacks: [a]\n```\n\n- [ ] a\n",
			want:    contract(repos, `{"unreadable":"acks: [a]\n"}`),
		},
		{
			name:    "an empty block after a todo",
			content: frontPrefix + "## S\n\n- [ ] a\n\n```ratchet\n\n```\n",
			want:    contract(repos, `{"unreadable":""}`),
		},
		{
			name:    "a block in a list",
			content: frontPrefix + "## S\n\n- ```ratchet\n  gate: [x]\n  ```\n- [ ] a\n",
			want:    contract(repos, `{"unreadable":"gate: [x]\n"}`),
		},
		{
			name:    "blocks above the first step",
			content: frontPrefix + "```ratchet\nacks: [a]\n```\n\n## P\n\n```ratchet\nacks: [b]\n```\n\n" + section("S", "acks: [c]", " ") + section("T", "", " "),
			want:    contract(repos, `{"unreadable":"acks: [a]\nacks: [b]\nacks: [c]\n"},{"unreadable":"acks: [a]\nacks: [b]\n"}`),
		},
		{
			name:    "a block in prose after a step",
			content: frontPrefix + section("S", "", " ") + "## P\n\n```ratchet\nack: [b]\n```\n",
			want:    contract(repos, "null"),
		},
		{
			name:    "a block in Decisions",
			content: frontPrefix + section("S", "", " ") + "## Decisions\n\n```ratchet\nack: [b]\n```\n",
			want:    contract(repos, "null"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got, _ := forms(t, test.content); got != test.want {
				t.Errorf("got  %s\nwant %s", got, test.want)
			}
		})
	}
}

// Line endings and a byte order mark are no part of the text.
func TestLineEndingsDoNotChangeTheHashes(t *testing.T) {
	t.Parallel()

	content := read(t, "plan.md")
	want := hashes(t, content)
	for name, spelled := range map[string]string{
		"CRLF": strings.ReplaceAll(content, "\n", "\r\n"),
		"CR":   strings.ReplaceAll(content, "\n", "\r"),
		"BOM":  "\ufeff" + content,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := hashes(t, spelled); got != want {
				t.Errorf("%+v, want %+v", got, want)
			}
		})
	}
}

func TestAPlanThatCannotBeHashed(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"a document": "# Notes\n",
		"an error":   "---\nratchet: 1\nplan: nope\n---\n",
		"bad text":   frontPrefix + "a\xff\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := status.Hash(plan.Parse([]byte(content)))
			if err == nil || got != (status.Hashes{}) {
				t.Errorf("%+v, %v", got, err)
			}
			// A caller reads the lines of a plan's own errors.
			var unreadable *status.Unreadable
			if name == "an error" && !errors.As(err, &unreadable) {
				t.Errorf("%v", err)
			}
		})
	}
}

// formatted.md is unformatted.md as this wrote it, which changes its wrapping,
// emphasis, list markers, numbering and table padding:
//
//	npx prettier@3.10.3 --no-config --prose-wrap always \
//	    --embedded-language-formatting off --write formatted.md
func TestAPlanThatPrettierFormattedKeepsItsHashes(t *testing.T) {
	t.Parallel()

	before, after := read(t, "unformatted.md"), read(t, "formatted.md")
	if before == after {
		t.Fatal("the two files are the same")
	}
	if got, want := hashes(t, after), hashes(t, before); got != want {
		_, gotText := forms(t, after)
		_, wantText := forms(t, before)
		t.Errorf("%+v, want %+v\n%s\n%s", got, want, gotText, wantText)
	}
}
