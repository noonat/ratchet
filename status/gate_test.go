package status_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// gates returns the gate of each step of the content.
func gates(t *testing.T, content string) map[string][]status.Command {
	t.Helper()
	p, _ := parse(t, content)
	out := map[string][]status.Command{}
	for _, s := range p.Steps() {
		commands, err := status.Gate(p, s)
		if err != nil {
			t.Fatal(err)
		}
		out[s.Title] = commands
	}
	return out
}

func command(run, repo, dir string) status.Command {
	return status.Command{Run: run, Repo: repo, Dir: dir}
}

func TestAStepRunsThePlansCommandsThenItsOwn(t *testing.T) {
	t.Parallel()

	content := "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\ngates: [make a]\n---\n" +
		section("Both", "gates: [make b]", " ") + section("Plan only", "", " ")
	got := gates(t, content)
	want := map[string][]status.Command{
		"Both":      {command("make a", "api", "."), command("make b", "api", ".")},
		"Plan only": {command("make a", "api", ".")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("gates %+v, want %+v", got, want)
	}
}

func TestARepeatedCommandIsDropped(t *testing.T) {
	t.Parallel()

	content := "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api, web]\n" +
		"gates:\n  - {run: make, repo: api, timeout: 1m}\n  - {run: test, repo: web, dir: app}\n---\n" +
		section("Step", strings.Join([]string{
			"gates:",
			"  - {run: make, repo: api, dir: ./, timeout: 2m}", // the plan's first
			"  - {run: make, repo: web}",                       // another repository
			"  - {run: make, repo: api, dir: app}",             // another directory
			"  - {run: test, repo: web, dir: ./app/}",          // the plan's second
			"  - {run: test, repo: web}",
			"  - {run: lint, repo: api}",
			"  - {run: lint, repo: api, dir: .}",
		}, "\n"), " ")
	first := command("make", "api", ".")
	first.Timeout = time.Minute
	want := []status.Command{
		first,
		command("test", "web", "app"),
		command("make", "web", "."),
		command("make", "api", "app"),
		command("test", "web", "."),
		command("lint", "api", "."),
	}
	if got := gates(t, content)["Step"]; !slices.Equal(got, want) {
		t.Errorf("gate %+v\nwant %+v", got, want)
	}
}

func TestAStepWithNoCommandHasAnEmptyGate(t *testing.T) {
	t.Parallel()

	p, _ := parse(t, frontPrefix+section("Step", "", " "))
	commands, err := status.Gate(p, p.Steps()[0])
	if err != nil || len(commands) != 0 {
		t.Errorf("gate %+v, %v", commands, err)
	}
}

func TestAGateThatCannotBeReadIsAnError(t *testing.T) {
	t.Parallel()

	plainSuffix := section("Step", "", " ")
	tests := []struct {
		name    string
		content string
		// lines are those that the error gives.
		lines []string
	}{
		{
			name:    "the step's block",
			content: frontPrefix + section("Step", "gate: [x]", " "),
			lines:   []string{"line 9: "},
		},
		{
			name:    "two errors",
			content: frontPrefix + section("Step", "gate: [x]\nack: [y]", " "),
			lines:   []string{"line 9: ", "; line 10: "},
		},
		{
			name:    "a block above the first step",
			content: frontPrefix + "```ratchet\ngates: [x]\n```\n\n" + plainSuffix,
			lines:   []string{"line 6: "},
		},
		{
			name:    "the front matter",
			content: "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\ngate: [x]\n---\n" + plainSuffix,
			lines:   []string{"line 5: "},
		},
		{
			name:    "a newer version",
			content: "---\nratchet: 2\nplan: p-1234abcd\n---\n" + plainSuffix,
			lines:   []string{"line 2: "},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(test.content))
			commands, err := status.Gate(p, p.Steps()[0])
			var unreadable *status.Unreadable
			if commands != nil || !errors.As(err, &unreadable) || len(unreadable.Problems) != len(test.lines) {
				t.Fatalf("gate %+v, error %v", commands, err)
			}
			for _, line := range test.lines {
				if !strings.Contains(err.Error(), line) {
					t.Errorf("error %q does not give %q", err, line)
				}
			}
		})
	}
}

func TestOnlyAStepOfAPlanHasAGate(t *testing.T) {
	t.Parallel()

	p, _ := parse(t, frontPrefix+"## Notes\n\nProse.\n\n"+section("Step", "", " "))
	if commands, err := status.Gate(p, p.Sections[0]); err == nil || commands != nil {
		t.Errorf("a section of prose: %+v, %v", commands, err)
	}
	document := plan.Parse([]byte("# Notes\n"))
	if commands, err := status.Gate(document, p.Steps()[0]); err == nil || commands != nil {
		t.Errorf("a document: %+v, %v", commands, err)
	}
	if r, err := status.Steps(document, nil); err == nil || r != nil {
		t.Errorf("a document's steps: %+v, %v", r, err)
	}
}
