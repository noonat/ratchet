package plan_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

const park = `{"at":"2026-12-21T09:14:40Z","event":"park","by":"user","reason":"x"}`

// record is a plan whose record holds the lines, the first of which is line 12.
func record(lines ...string) string {
	return frontPrefix + "## Step\n\n- [ ] a\n\n## Record\n\n```ratchet-record\n" + strings.Join(lines, "\n") + "\n```\n"
}

// Each bad row makes the plan unreadable at its line, and the others are read.
func TestABadRow(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-1/1")
	testutil.Covers(t, "STA-1/2")
	testutil.Covers(t, "STA-2/2")
	testutil.Covers(t, "FMT-11/3")

	const headPrefix = `{"at":"2026-12-21T09:14:40Z",`
	const gatePrefix = headPrefix + `"event":"gate","by":"ratchet","step":"s","title":"t","run":"r","repo":"a","dir":".",`
	const tailSuffix = `"ms":1,"before":{},"after":{}}`
	const closingPrefix = headPrefix + `"event":"close","by":"ratchet","step":"s","title":"t","trees":{},"acks":[],`
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "an event that is not one",
			line: headPrefix + `"event":"closed","by":"ratchet"}`,
			want: `has an unknown event "closed"`,
		},
		{
			name: "an extra field",
			line: gatePrefix + `"exit":0,"note":"n",` + tailSuffix,
			want: `has an unknown field "note"`,
		},
		{
			name: "a field in capitals",
			line: headPrefix + `"event":"park","by":"user","Reason":"x"}`,
			want: `has an unknown field "Reason"`,
		},
		{
			name: "a missing field",
			line: headPrefix + `"event":"park","by":"user"}`,
			want: `has no "reason" field`,
		},
		{
			name: "a missing common field",
			line: `{"event":"park","by":"user","reason":"x"}`,
			want: `has no "at" field`,
		},
		{
			name: "no event",
			line: headPrefix + `"by":"user","reason":"x"}`,
			want: `has no "event" field`,
		},
		{
			name: "an event that is not text",
			line: headPrefix + `"event":1}`,
			want: `"event": has to be text`,
		},
		{
			name: "a role that is not the event's",
			line: headPrefix + `"event":"close","by":"agent","step":"s","title":"t","relied":[],"trees":{},"acks":[]}`,
			want: `a "close" row cannot be written by "agent"`,
		},
		{
			name: "checked by an agent",
			line: headPrefix + `"event":"checked","by":"agent","step":"s","title":"t","relied":[],"trees":{}}`,
			want: `a "checked" row cannot be written by "agent"`,
		},
		{
			name: "a role that is not one",
			line: headPrefix + `"event":"park","by":"me","reason":"x"}`,
			want: `a "park" row cannot be written by "me"`,
		},
		{
			name: "not JSON",
			line: `{"at":`,
			want: "not valid JSON: EOF",
		},
		{
			name: "no end",
			line: headPrefix + `"event":"park","by":"user","reason":"x"`,
			want: "not valid JSON: EOF",
		},
		{
			name: "a list",
			line: `[1]`,
			want: "not a JSON object",
		},
		{
			name: "two objects",
			line: park + park,
			want: "not one JSON object: there is text after it",
		},
		{
			name: "a blank line",
			line: "",
			want: "not valid JSON: EOF",
		},
		{
			name: "a field twice",
			line: headPrefix + `"event":"park","by":"user","reason":"x","reason":"y"}`,
			want: `has the field "reason" twice`,
		},
		{
			name: "null",
			line: headPrefix + `"event":"park","by":"user","reason":null}`,
			want: `"reason": has to be text, not null`,
		},
		{
			name: "a number for text",
			line: headPrefix + `"event":"park","by":"user","reason":1}`,
			want: `"reason": has to be text`,
		},
		{
			name: "a time with a fraction",
			line: `{"at":"2026-12-21T09:14:40.5Z","event":"park","by":"user","reason":"x"}`,
			want: `"at": has to be a UTC time such as 2026-12-21T09:14:40Z`,
		},
		{
			name: "a time with an offset",
			line: `{"at":"2026-12-21T09:14:40+01:00","event":"park","by":"user","reason":"x"}`,
			want: `"at": has to be a UTC time such as 2026-12-21T09:14:40Z`,
		},
		{
			name: "an exit and an end",
			line: gatePrefix + `"exit":0,"ended":"killed",` + tailSuffix,
			want: `has to have "ended" when "exit" is null, and only then`,
		},
		{
			name: "neither",
			line: gatePrefix + `"exit":null,` + tailSuffix,
			want: `has to have "ended" when "exit" is null, and only then`,
		},
		{
			name: "another end",
			line: gatePrefix + `"exit":null,"ended":"lost",` + tailSuffix,
			want: `"ended": has to be one of timed-out, killed, not-started`,
		},
		{
			name: "text for an exit",
			line: gatePrefix + `"exit":"0",` + tailSuffix,
			want: `"exit": has to be a whole number or null`,
		},
		{
			name: "a fraction of a millisecond",
			line: gatePrefix + `"exit":0,"ms":1.5,"before":{},"after":{}}`,
			want: `"ms": has to be a whole number`,
		},
		{
			name: "a list for a map",
			line: gatePrefix + `"exit":0,"ms":1,"before":[],"after":{}}`,
			want: `"before": has to be a map from each repository to its fingerprint or null`,
		},
		{
			name: "a number for a fingerprint",
			line: gatePrefix + `"exit":0,"ms":1,"before":{"a":1},"after":{}}`,
			want: `"before": has to be a map from each repository to its fingerprint or null`,
		},
		{
			name: "a repository twice",
			line: gatePrefix + `"exit":0,"ms":1,"before":{"a":"1","a":"2"},"after":{}}`,
			want: `"before": has to be a map from each repository to its fingerprint or null`,
		},
		{
			name: "a null ack",
			line: headPrefix + `"event":"close","by":"ratchet","step":"s","title":"t","relied":[],"trees":{},"acks":[null]}`,
			want: `"acks": has to be a list of text, not null`,
		},
		{
			name: "a null list",
			line: closingPrefix + `"relied":null}`,
			want: `"relied": has to be a list of gate passes, not null`,
		},
		{
			name: "an extra field of a pass",
			line: closingPrefix + `"relied":[{"x":1}]}`,
			want: `"relied": an item: has an unknown field "x"`,
		},
		{
			name: "a missing field of a pass",
			line: closingPrefix + `"relied":[{}]}`,
			want: `"relied": an item: has no "run" field`,
		},
		{
			name: "a channel",
			line: headPrefix + `"event":"ack","by":"user","step":"s","title":"t","ack":"a","channel":"mail"}`,
			want: `"channel": has to be one of cli, prompt, relay, tool`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(record(park, tt.line, park)))
			// The reason is the last part, after the reader's own words.
			want := []string{"13: the record row: " + tt.want}
			if got := errorsOf(p); !slices.Equal(got, want) {
				t.Errorf("errors:\n%q\nwant\n%q", got, want)
			}
			if len(p.Rows) != 2 || p.Rows[0].Line != 12 || p.Rows[1].Line != 14 {
				t.Errorf("rows %+v", p.Rows)
			}
		})
	}
}

// Status uses the order of the file, whatever the times say (STA-1).
func TestRowsAreInTheOrderOfTheFile(t *testing.T) {
	t.Parallel()

	later := strings.Replace(park, "2026", "2027", 1)
	p := plan.Parse([]byte(record(later, park)))
	if p.Errors != nil || len(p.Rows) != 2 || p.Rows[0].At.Year() != 2027 || p.Rows[1].At.Year() != 2026 {
		t.Errorf("rows %+v, errors %q", p.Rows, errorsOf(p))
	}
}

func TestWhereTheRecordIs(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-11/4")

	const after = "there is text after the record, which has to be last in the file"
	const place = "a record block is under a level-2 Record heading, outside any list or quote"
	const cut = "11: the block that opens at line 11 has no closing line, so where it ends is a guess; add one"
	const unfenced = "the record's rows go in a block fenced ratchet-record"
	const open = "```ratchet-record\n" + park + "\n```\n"
	const topPrefix = "## Step\n\n- [ ] a\n\n## Record\n\n"
	tests := []struct {
		name string
		body string
		want []string
		rows int
	}{
		{
			name: "no record",
			body: "## Step\n\n- [ ] a\n\n## Record\n\nNone yet.\n",
		},
		{
			name: "blank lines after it",
			body: topPrefix + open + "\n  \n\n",
			rows: 1,
		},
		{
			name: "no line ending",
			body: topPrefix + "```ratchet-record\n" + park + "\n```",
			rows: 1,
		},
		{
			name: "no rows",
			body: topPrefix + "```ratchet-record\n```\n",
		},
		// Prettier writes a line into an empty fence.
		{
			name: "one blank line",
			body: topPrefix + "```ratchet-record\n\n```\n",
		},
		{
			name: "blank lines",
			body: topPrefix + "```ratchet-record\n  \n\t\n```\n",
		},
		{
			name: "a blank line before a row",
			body: topPrefix + "```ratchet-record\n\n" + park + "\n```\n",
			want: []string{"12: the record row: not valid JSON: EOF"},
			rows: 1,
		},
		{
			name: "a blank line between rows",
			body: topPrefix + "```ratchet-record\n" + park + "\n\n" + park + "\n```\n",
			want: []string{"13: the record row: not valid JSON: EOF"},
			rows: 2,
		},
		{
			name: "text after it",
			body: topPrefix + open + "\nMore.\n",
			want: []string{"15: " + after},
			rows: 1,
		},
		{
			name: "a definition after it",
			body: topPrefix + open + "[a]: /b\n",
			want: []string{"14: " + after},
			rows: 1,
		},
		{
			name: "a second record",
			body: topPrefix + open + "\n" + open,
			want: []string{"15: " + after, "15: " + place},
			rows: 1,
		},
		{
			name: "another heading",
			body: "## Step\n\n- [ ] a\n\n## Records\n\n" + open,
			want: []string{"11: " + place},
		},
		{
			name: "a level-3 heading",
			body: "## Step\n\n- [ ] a\n\n### Record\n\n" + open,
			want: []string{"11: " + place},
		},
		{
			name: "prose between",
			body: topPrefix + "Text.\n\n" + open,
			want: []string{"13: " + place},
		},
		{
			name: "in a list",
			body: topPrefix + "- x\n\n  ```ratchet-record\n  ```\n",
			want: []string{"13: " + place},
		},
		{
			name: "at the start of the body",
			body: open,
			want: []string{"5: " + place},
		},
		{
			name: "other words on the fence",
			body: topPrefix + "```ratchet-record v2\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet-record v2"`},
		},
		{
			name: "capitals",
			body: topPrefix + "```Ratchet-Record\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "Ratchet-Record"`},
		},
		{
			name: "not closed",
			body: topPrefix + "```ratchet-record\n" + park + "\n",
			want: []string{cut},
		},
		{
			name: "not closed, with blank lines",
			body: topPrefix + "```ratchet-record\n\n\n",
			want: []string{cut},
		},
		{
			name: "one letter short",
			body: topPrefix + "```ratchet-recrd\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet-recrd"`},
		},
		{
			name: "two words",
			body: topPrefix + "```ratchet record\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet record"`},
		},
		{
			name: "punctuation",
			body: topPrefix + "```{ratchet-record}\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "{ratchet-record}"`},
		},
		{
			name: "two letters swapped",
			body: topPrefix + "```ratchet-recrod\n" + park + "\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet-recrod"`},
		},
		{
			name: "cut short",
			body: topPrefix + "```ratchet-rec\n" + park + "\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet-rec"`},
		},
		{
			name: "with a suffix",
			body: topPrefix + "```ratchet-record-old\n" + park + "\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet-record-old"`},
		},
		{
			name: "ratchet in a section with no todo",
			body: topPrefix + "```ratchet\n" + park + "\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "ratchet"`},
		},
		{
			name: "a step block of a step titled Record",
			body: "## Record\n\n```ratchet\n```\n\n- [ ] a\n",
		},
		{
			name: "in a quote that ends early",
			body: topPrefix + "> ```ratchet-record\n" + park + "\n> ```\n",
			want: []string{
				cut, "11: " + place, "13: the block that opens at line 13 has no closing line, so where it ends is a guess; add one",
			},
		},
		{
			name: "misspelled elsewhere",
			body: "## Step\n\n```ratchet-recrd\n```\n\n- [ ] a\n",
			want: []string{"7: " + place},
		},
		// Two edits make the record only under its heading.
		{
			name: "two edits elsewhere",
			body: "## Step\n\n- [ ] a\n\n## Notes\n\n```ratchet-reco\n```\n",
		},
		{
			name: "two letters swapped elsewhere",
			body: "## Step\n\n```ratchet-recrod\n```\n\n- [ ] a\n",
			want: []string{"7: " + place},
		},
		{
			name: "a later word",
			body: "## Step\n\n```yaml ratchet-record\n```\n\n- [ ] a\n",
			want: []string{"7: " + place},
		},
		{
			name: "two edits in a list under the heading",
			body: topPrefix + "- ```ratchet-reco\n  ```\n",
			want: []string{"11: " + place},
		},
		{
			name: "ratchet in a list under the heading",
			body: topPrefix + "- ```ratchet\n  ```\n",
			want: []string{"11: " + place},
		},
		{
			name: "an example in a longer fence",
			body: "## Step\n\n- [ ] a\n\n````md\n" + open + "````\n",
		},
		{
			name: "another block under the heading",
			body: topPrefix + "````md\n" + open + "````\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not "md"`},
		},
		{
			name: "a fence with no name",
			body: topPrefix + "```\n" + park + "\n```\n",
			want: []string{`11: the record's fence says ratchet-record and nothing else, not ""`},
		},
		{
			name: "indented code",
			body: topPrefix + "    " + park + "\n",
			want: []string{"11: " + unfenced},
		},
		{
			name: "rows with no fence",
			body: topPrefix + park + "\n" + park + "\n",
			want: []string{"11: " + unfenced},
		},
		{
			name: "a brace below a line",
			body: topPrefix + "Rows:\n{\n",
			want: []string{"11: " + unfenced},
		},
		{
			name: "a brace within a line",
			body: topPrefix + "a {b}\n",
		},
		{
			name: "code of a step titled Record",
			body: "## Record\n\n```sh\n```\n\n- [ ] a\n",
		},
		{
			name: "braces of a step titled Record",
			body: "## Record\n\n{x}\n\n- [ ] a\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(frontPrefix + tt.body))
			if got := errorsOf(p); !slices.Equal(got, tt.want) || len(p.Rows) != tt.rows {
				t.Errorf("errors %q, %d rows\nwant %q, %d", got, len(p.Rows), tt.want, tt.rows)
			}
		})
	}
}

func TestAMergeConflict(t *testing.T) {
	t.Parallel()

	const inRecord = "a merge conflict marker in the record: keep both sides' rows, the current side's first, " +
		"delete the marker lines and, in a diff3 conflict, the lines from ||||||| to =======, and nothing else, then run ratchet check"
	const outside = "a merge conflict marker: resolve the conflict before the plan is worked"
	const stepPrefix = "## A\n\n- [ ] a\n\n"

	// The record's own markers, at lines 12 to 16.
	p := plan.Parse([]byte(record("<<<<<<< HEAD", park, "=======", park, ">>>>>>> other")))
	equal(t, errorsOf(p), []string{"12: " + inRecord})
	if len(p.Rows) != 2 {
		t.Errorf("rows %+v", p.Rows)
	}
	// One line of the three is still a marker.
	for _, marker := range []string{"=======", "||||||| base"} {
		p = plan.Parse([]byte(record(park, marker)))
		equal(t, errorsOf(p), []string{"13: " + inRecord})
	}

	tests := []struct {
		name string
		body string
		want []string
	}{
		// The second marker starts a quote, which would hide the todo.
		{
			name: "around steps",
			body: stepPrefix + "<<<<<<< HEAD\n## B\n=======\n## C\n>>>>>>> x\n- [ ] c\n",
			want: []string{"9: " + outside},
		},
		{
			name: "only the closing one",
			body: stepPrefix + ">>>>>>> x\n",
			want: []string{"9: " + outside},
		},
		{
			name: "a title underlined",
			body: "Title\n=======\n\n" + stepPrefix,
			want: nil,
		},
		{
			name: "seven with no space",
			body: stepPrefix + "<<<<<<<HEAD\n",
			want: nil,
		},
		{
			name: "indented",
			body: stepPrefix + "  <<<<<<< HEAD\n",
			want: nil,
		},
		{
			name: "in code",
			body: stepPrefix + "```\n<<<<<<< HEAD\n=======\n>>>>>>> x\n```\n\n    <<<<<<< HEAD\n",
			want: nil,
		},
		{
			name: "after a CR",
			body: strings.ReplaceAll(stepPrefix+"<<<<<<< HEAD\n", "\n", "\r"),
			want: []string{"9: " + outside},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(frontPrefix + tt.body))
			if got := errorsOf(p); !slices.Equal(got, tt.want) {
				t.Errorf("errors %q, want %q", got, tt.want)
			}
		})
	}
}

// A conflict within one step block is that step's (FMT-10). Below a command,
// ======= is valid YAML that changes the command.
func TestAMergeConflictInAStepBlock(t *testing.T) {
	t.Parallel()

	for name, lines := range map[string][]string{
		"the three":     {"gates:", "<<<<<<< HEAD", "  - a", "=======", "  - b", ">>>>>>> x"},
		"one left over": {"gates:", "- make", "======="},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, _, unknown := parse(oneRepoPrefix + stepWith(lines...) + "\n" + otherStep("acks: [x]"))
			line := map[string]string{"the three": "10", "one left over": "11"}[name]
			equal(t, unknown[0], []string{line + ": a merge conflict marker in the step block"})
			if p.Errors != nil || unknown[1] != nil {
				t.Errorf("errors %q and %q", errorsOf(p), unknown[1])
			}
		})
	}
}

// A newer format can write its items and its record in other ways, so nothing
// is said about them.
func TestTheRecordOfANewerFormat(t *testing.T) {
	t.Parallel()

	content := matter("ratchet: 2", "plan: p-1234abcd") + "## A\n\n- [ ] a\n- [ ] a\n\n```ratchet-record\nrows\n```\n"
	p := plan.Parse([]byte(content))
	equal(t, errorsOf(p), []string{"2: the plan is format version 2, and this ratchet reads version 1"})
}
