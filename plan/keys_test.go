package plan

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// keyTable returns the cells of each row of the first table under a heading of
// the format's document, which has as many columns as rule.
func keyTable(t *testing.T, heading, rule string) [][]string {
	t.Helper()
	content, err := os.ReadFile("../docs/plan-format.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(content), "\n### "+heading+". ")
	if !found {
		t.Fatalf("docs/plan-format.md has no %s", heading)
	}
	_, table, found := strings.Cut(section, rule+"\n")
	if !found {
		t.Fatalf("%s has no table %s", heading, rule)
	}
	var rows [][]string
	for line := range strings.Lines(table) {
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			break
		}
		rows = append(rows, []string{strings.Trim(cells[1], " `"), strings.TrimSpace(cells[2])})
	}
	return rows
}

func TestTheKeyTableIsTheParsersList(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-2/5")

	var parser []string
	for _, k := range frontKeys {
		parser = append(parser, fmt.Sprintf("%s required=%v", k.name, k.required))
	}
	var table []string
	for _, row := range keyTable(t, "FMT-2", "| --- | --- | --- | --- |") {
		table = append(table, fmt.Sprintf("%s required=%v", row[0], row[1] == "yes"))
	}
	// The floor fails a pattern that no longer finds the rows (ENG-10).
	if len(table) < 7 {
		t.Fatalf("found %d rows: %q", len(table), table)
	}
	if !slices.Equal(table, parser) {
		t.Errorf("the table has %q\nthe parser has %q", table, parser)
	}
}

func TestTheBlockTableIsTheParsersList(t *testing.T) {
	t.Parallel()

	var table []string
	for _, row := range keyTable(t, "FMT-9", "| --- | --- | --- |") {
		table = append(table, row[0])
	}
	if len(table) < 5 || !slices.Equal(table, names(blockFields)) {
		t.Errorf("the table has %q\nthe parser has %q", table, names(blockFields))
	}
}

// Each allowed key is given a value that no key takes, so a reader that skips
// its value is found.
func TestEveryKeyChecksItsValue(t *testing.T) {
	t.Parallel()

	for _, k := range frontKeys {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			content := "---\nratchet: 1\nplan: p-1234abcd\n---\n"
			if k.required {
				content = strings.Replace(content, k.name+": ", "was_"+k.name+": ", 1)
			}
			content = strings.Replace(content, "---\n", "---\n"+k.name+": {x: 1}\n", 1)
			p := Parse([]byte(content))
			if !slices.ContainsFunc(p.Errors, func(e Problem) bool {
				return e.Line == 2 && strings.HasPrefix(e.Message, `"`+k.name+`" has to be `)
			}) {
				t.Errorf("errors %v", p.Errors)
			}
		})
	}
	stepPrefix := "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\n---\n## Step\n\n```ratchet\n"
	for _, k := range blockFields {
		t.Run("a block's "+k.name, func(t *testing.T) {
			t.Parallel()
			p := Parse([]byte(stepPrefix + k.name + ": {x: 1}\n```\n\n- [ ] a\n"))
			errors := p.Steps()[0].Errors
			if len(errors) != 1 || errors[0].Line != 9 || !strings.HasPrefix(errors[0].Message, `"`+k.name+`" has to be `) {
				t.Errorf("errors %v", errors)
			}
		})
	}
	for _, k := range ackFields {
		t.Run("an ack's "+k.name, func(t *testing.T) {
			t.Parallel()
			content := "acks:\n  - name: x\n    " + k.name + ": {x: 1}\n"
			if k.name == "name" {
				content = "acks:\n  - claim: x\n    name: {x: 1}\n"
			}
			p := Parse([]byte(stepPrefix + content + "```\n\n- [ ] a\n"))
			want := Problem{Line: 11, Message: `"` + k.name + `" has to be text, not a mapping`}
			if !slices.Equal(p.Steps()[0].Errors, []Problem{want}) {
				t.Errorf("errors %v, want %v", p.Steps()[0].Errors, want)
			}
		})
	}
	gatePrefix := "---\nratchet: 1\nplan: p-1234abcd\ngates:\n  - run: x\n"
	for _, k := range gateFields {
		t.Run("a gate's "+k.name, func(t *testing.T) {
			t.Parallel()
			content := gatePrefix + "    " + k.name + ": {x: 1}\n---\n"
			if k.name == "run" {
				content = strings.Replace(content, "run: x", "dir: x", 1)
			}
			p := Parse([]byte(content))
			want := Problem{Line: 6, Message: `"` + k.name + `" has to be text, not a mapping`}
			if !slices.Equal(p.Errors, []Problem{want}) {
				t.Errorf("errors %v, want %v", p.Errors, want)
			}
		})
	}
}
