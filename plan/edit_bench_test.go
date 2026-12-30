package plan_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/noonat/ratchet/plan"
)

// largePlan has 50 steps of 10 wrapped todos, and 1,000 rows.
func largePlan() []byte {
	var out strings.Builder
	out.WriteString(frontPrefix + "# Large\n")
	for step := range 50 {
		fmt.Fprintf(&out, "\n## Step %d\n\nSome prose about the step, with `code` and [a link](url).\n\n", step)
		for todo := range 10 {
			fmt.Fprintf(&out, "- [ ] Todo %d of the step, which has enough words to be\n      wrapped onto a second line.\n", todo)
		}
	}
	out.WriteString("\n## Record\n\n```ratchet-record\n" + strings.Repeat(park+"\n", 1000) + "```\n")
	return []byte(out.String())
}

// Every edit parses its result, so these compare an edit with a parse alone:
//
//	go test ./plan -run '^$' -bench . -benchmem
func BenchmarkParseLargePlan(b *testing.B) {
	content := largePlan()
	b.SetBytes(int64(len(content)))
	for b.Loop() {
		plan.Parse(content)
	}
}

func BenchmarkEditLargePlan(b *testing.B) {
	content := largePlan()
	id := plan.Parse(content).Steps()[25].Todos[5].ID
	edit := plan.StartTodo(id)
	b.SetBytes(int64(len(content)))
	for b.Loop() {
		if _, err := edit.Apply(content); err != nil {
			b.Fatal(err)
		}
	}
}
