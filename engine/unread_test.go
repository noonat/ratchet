package engine_test

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// A heading that is underlined with one dash ends the section above it, so
// neither section is read for the other's gates (FMT-10).
func TestASingleDashHeadingEndsTheSectionAbove(t *testing.T) {
	t.Parallel()

	const block = "```ratchet\ngates:\n  - {run: make, repo: app}\n```\n\n"
	const hidden = "gates:\n  - \"false\""
	const example = "```yaml\ngates: [make]\n```\n\n"
	tests := []struct {
		name string
		// body is the first step's, and next what the second step holds above
		// its todo.
		body string
		next string
		// refused is the index of the step that cannot be closed.
		refused int
	}{
		{
			name:    "gates above, a block below",
			body:    hidden,
			next:    block,
			refused: 0,
		},
		{
			name:    "a clean step above, an example below",
			body:    "Text.",
			next:    example,
			refused: 1,
		},
		{
			name:    "a key underlined with one dash",
			body:    "Text.\n\ngates:\n-",
			next:    block,
			refused: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := unread(t, tt.body)
			// A step block with a gate needs the plan's repositories.
			c.content = strings.Replace(c.content, "plan: p-33333333\n", "plan: p-33333333\nrepos: [app]\n", 1)
			c.content = strings.Replace(c.content, "- [/] Stream the rows\n",
				"- [x] Stream the rows\n\nShip\n-\n\n"+tt.next+"- [x] Tag it\n", 1)
			c.write("plan.md", c.content)
			steps := plan.Parse([]byte(c.content)).Steps()
			other := 1 - tt.refused
			if errs := steps[other].Errors; len(errs) > 0 {
				t.Errorf("step %d: %+v", other, errs)
			}
			_ = c.wantRefused(c.doneStep(steps[tt.refused].ID), api.CodeUnreadableBlock)
		})
	}
}

func TestAGatesKeyInAnyCaseIsNotRead(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"Gates:", "GATES:", `"Gates":`} {
		c := unread(t, key+` ["false"]`)
		_ = c.wantRefused(c.doneStep(plan.Parse([]byte(c.content)).Steps()[0].ID), api.CodeUnreadableBlock)
	}
}

// What is meant as gates above the first step is meant for every step, so no
// step closes (FMT-10).
func TestGatesAboveTheFirstStepThatAreNotReadRefuseEveryClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/7")

	const gate = `gates: ["false"]`
	tests := []struct {
		name  string
		above string
	}{
		{
			name:  "a yaml fence",
			above: "```yaml\n" + gate + "\n```",
		},
		{
			name:  "indented code",
			above: "Text.\n\n    " + gate,
		},
		{
			name:  "an indented ratchet fence",
			above: "Text.\n\n    ```ratchet\n    " + gate + "\n    ```",
		},
		{
			name:  "a comment",
			above: "<!--\n```ratchet\n" + gate + "\n```\n-->",
		},
		{
			name:  "a paragraph in any case",
			above: `Gates: ["false"]`,
		},
		{
			name:  "a section with no todo",
			above: "## Context\n\n" + gate,
		},
		{
			name:  "underlined with dashes",
			above: gate + "\n---",
		},
		{
			name: "beside a step block",
			// The block itself is refused too.
			above: "```ratchet\nacks: [reviewed]\n```\n\nText.\n\n    ```ratchet\n    " + gate + "\n    ```",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := unread(t, "Text.")
			c.edit("## Stream", tt.above+"\n\n## Stream")
			content := c.read()
			refusal := c.wantRefused(c.doneStep(plan.Parse([]byte(content)).Steps()[0].ID), api.CodeUnreadableBlock)
			lines := strings.Split(content, "\n")
			named := false
			for i, line := range lines {
				if strings.Contains(strings.ToLower(line), "gates:") || strings.Contains(line, "```ratchet") {
					named = named || refusal.Line == i+1 || strings.Contains(refusal.Message, "was not read")
				}
			}
			if !named || !strings.Contains(refusal.Message, "was not read") && tt.name != "beside a step block" {
				t.Errorf("line %d: %q", refusal.Line, refusal.Message)
			}
			var found []int
			for _, p := range plan.Parse([]byte(content)).AboveSteps {
				found = append(found, p.Line)
			}
			if len(found) == 0 || refusal.Line != found[0] {
				t.Errorf("line %d, problems at %v", refusal.Line, found)
			}
			checked, err := c.engine.Check(t.Context(), c.scope(), nil)
			if err != nil || len(checked.Findings.Findings) == 0 {
				t.Errorf("check %v %+v", err, checked)
			}
			if len(c.ran) != 0 || c.read() != content {
				t.Errorf("ran %q, or the plan changed", c.ran)
			}
		})
	}
}

func TestExamplesAboveTheFirstStepThatAreAllowed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		above string
	}{
		{
			name:  "in Decisions",
			above: "## Decisions\n\n```yaml\ngates: [make]\n```\n\n    ```ratchet\n    gates: [make]\n    ```",
		},
		{
			name:  "prose",
			above: "The plan's gates run for every step. Its `gates:` key is in front matter.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := unread(t, "Text.")
			c.edit("## Stream", tt.above+"\n\n## Stream")
			c.wantClosed(c.doneStep(plan.Parse([]byte(c.read())).Steps()[0].ID), "closed")
		})
	}
}
