package plan_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

func errorsOf(p *plan.Plan) []string {
	var out []string
	for _, e := range p.Errors {
		out = append(out, fmt.Sprintf("%d: %s", e.Line, e.Message))
	}
	return out
}

func matter(lines ...string) string {
	return "---\n" + strings.Join(lines, "\n") + "\n---\n"
}

func TestFrontMatterOfAPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-1/1")

	p := plan.Parse([]byte(matter("ratchet: 1", "plan: p-1234abcd")))
	if !p.IsPlan || p.Errors != nil || p.Version != 1 || p.ID != "p-1234abcd" {
		t.Errorf("plan %+v, errors %v", p, p.Errors)
	}

	p = plan.Parse([]byte(matter(
		"# the plan's own comment",
		"plan: p-0a9f0a9f",
		"repos: [api, web, 081]",
		"gates:",
		"  - {run: make check, repo: api}",
		"  - run: npm test",
		"    repo: web",
		"    dir: app",
		"    timeout: 90s",
		"priority: P0",
		"depends_on:",
		"  - p-3e9a0c51  # Add the invoice query",
		"  - p-b20f7d18",
		"group: billing",
		"ratchet: 1",
	)))
	wantGates := []plan.Gate{{
		Run:  "make check",
		Repo: "api",
		Line: 6,
	}, {
		Run:     "npm test",
		Repo:    "web",
		Dir:     "app",
		Timeout: 90 * time.Second,
		Line:    7,
	}}
	wantDependsOn := []plan.Dependency{{
		ID:   "p-3e9a0c51",
		Line: 13,
	}, {
		ID:   "p-b20f7d18",
		Line: 14,
	}}
	if p.Errors != nil || p.Version != 1 || p.ID != "p-0a9f0a9f" || p.Priority != "P0" || p.Group != "billing" ||
		!slices.Equal(p.Repos, []string{"api", "web", "081"}) || !slices.Equal(p.Gates, wantGates) ||
		!slices.Equal(p.DependsOn, wantDependsOn) {
		t.Errorf("plan %+v, errors %v", p, p.Errors)
	}
}

func TestClassification(t *testing.T) {
	t.Parallel()

	const (
		noRatchet = `1: front matter has no "ratchet" key`
		noPlan    = `1: front matter has no "plan" key`
		unclosed  = "1: front matter is not closed: it needs a second --- line"
	)
	tests := []struct {
		name    string
		content string
		isPlan  bool
		errors  []string
		covers  []string
	}{
		{
			name:    "no front matter",
			content: "## Step\n\n- [ ] a\n",
		},
		{
			name:    "an empty file",
			content: "",
		},
		{
			name:    "empty front matter",
			content: "---\n---\n## Step\n\n- [ ] a\n",
		},
		{
			name:    "another tool's keys",
			content: matter("title: notes"),
		},
		{
			name:    "keys near others",
			content: matter("date: 2026-01-01", "lang: en"),
		},
		{
			name:    "a list",
			content: matter("- ratchet", "- plan"),
		},
		{
			name:    "text",
			content: matter("ratchet"),
		},
		{
			name:    "words two edits from ratchet",
			content: matter("matches: 1", "patches: 2", "watches: 3"),
		},
		{
			name:    "a transposition of ratchet",
			content: matter("ratchte: 1"),
			isPlan:  true,
			errors: []string{
				`1: front matter has no "ratchet" key`, `1: front matter has no "plan" key`,
				`2: front matter has an unknown key "ratchte"; did you mean "ratchet"?`,
			},
		},
		{
			name:    "two swaps of ratchet",
			content: matter("artchte: 1"),
		},
		{
			name:    "no space after ratchet",
			content: matter("ratchet:1"),
			isPlan:  true,
			errors:  []string{`2: front matter has to be a mapping, not "ratchet:1"`},
		},
		{
			name:    "no space after plan in unclosed front matter",
			content: "---\nplan:p-1234abcd\n\n## Step\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "a bad line above the first key",
			content: "---\n@\nratchet: 1\n\n## Step\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "a blank line after ---",
			content: "---\n\nratchet: 1\n",
		},
		{
			name:    "a marker and a comment above an indented mapping",
			content: "---\n--- # c\n  title: x\nratchet: 1\n---\n",
			isPlan:  true,
			errors:  []string{`4: front matter is not valid YAML: did not find expected <document start>`},
		},
		{
			name:    "a comment on the first line",
			content: "--- # plan\nratchet: 1\n---\n",
		},
		{
			name:    "a key in a mapping's value",
			content: "---\ntitle: |\n  x\nnote: a\n---\n",
		},
		{
			name:    "a nested key",
			content: matter("meta:", "  ratchet: 1"),
		},
		{
			name:    "a note with a tag and an anchor",
			content: matter("title: !x y", "tags: &t [a]", "more: *t"),
		},
		{
			name:    "a byte order mark",
			content: "\ufeff" + matter("ratchet: 1", "plan: p-1234abcd"),
			isPlan:  true,
		},
		{
			name:    "no ratchet key",
			content: matter("plan: p-1234abcd"),
			isPlan:  true,
			errors:  []string{noRatchet},
		},
		{
			name:    "a near miss of ratchet",
			content: matter("ratchett: 1"),
			isPlan:  true,
			errors:  []string{noRatchet, noPlan, `2: front matter has an unknown key "ratchett"; did you mean "ratchet"?`},
		},
		{
			name:    "ratchet in capitals",
			content: matter("Ratchet: 1", "plan: p-1234abcd"),
			isPlan:  true,
			errors:  []string{noRatchet, `2: front matter has an unknown key "Ratchet"; did you mean "ratchet"?`},
		},
		{
			name:    "one other key",
			content: matter("priority: high"),
			isPlan:  true,
			errors:  []string{noRatchet, noPlan, `2: "priority" has to be P0, P1, P2 or P3, not "high"`},
		},
		{
			name:    "no plan key",
			content: matter("ratchet: 1"),
			isPlan:  true,
			errors:  []string{noPlan},
		},
		{
			// The key is there, so it is not also said to be missing.
			name:    "keys with no value",
			content: matter("ratchet:", "plan:"),
			isPlan:  true,
			errors:  []string{`2: "ratchet" has no value`, `3: "plan" has no value`},
		},
		{
			name:    "not YAML",
			content: matter("title: a: b"),
			isPlan:  true,
			errors:  []string{"2: front matter is not valid YAML: mapping values are not allowed in this context"},
		},
		{
			// An indented mapping ends the first document by itself, so its
			// keys are not all of them.
			name:    "a key outdented",
			content: matter("  title: x", "ratchet: 1"),
			isPlan:  true,
			errors:  []string{"3: front matter is not valid YAML: did not find expected <document start>"},
		},
		{
			// --- inside a value marks no document.
			name:    "a key outdented under three hyphens",
			content: matter("  title: '---'", "ratchet: 1"),
			isPlan:  true,
			errors:  []string{"3: front matter is not valid YAML: did not find expected <document start>"},
		},
		{
			// The marker is below the mistake, which it did not cause.
			name:    "a key outdented above a document end",
			content: matter("  title: x", "ratchet: 1", "..."),
			isPlan:  true,
			errors:  []string{"3: front matter is not valid YAML: did not find expected <document start>"},
		},
		{
			name:    "text after a document end",
			content: matter("ratchet: 1", "plan: p-1234abcd", "...", "x: 1"),
			isPlan:  true,
			errors:  []string{"5: front matter is not valid YAML: did not find expected <document start>"},
		},
		{
			name:    "a plan key after a document end",
			content: matter("title: x", "...", "ratchet: 1"),
		},
		{
			name:    "a second document",
			content: matter("title: x", "--- # c", "ratchet: 1"),
		},
		{
			name:    "a second document in a plan",
			content: matter("ratchet: 1", "plan: p-1234abcd", "--- # c", "x: 1"),
			isPlan:  true,
			errors:  []string{"4: front matter holds a second YAML document"},
		},
		{
			name:    "unclosed",
			content: "---\nratchet: 1\nplan: p-1234abcd\n\n## Step\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "unclosed with a near miss",
			content: "---\nrachet: 1\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "unclosed and run into the body",
			content: "---\ntitle: x\nplan: p-1234abcd\n- [ ] a\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "a plan line under another mapping",
			content: "---\ntitle: x\n@\nplan: y\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "a mistake above the first key, unclosed",
			content: "---\ntitle: x\nbad: a: b\nratchet: 1\n",
			isPlan:  true,
			errors:  []string{unclosed},
		},
		{
			name:    "a plan line at line 101",
			content: "---\n" + strings.Repeat("x\n", 100) + "plan:y\n---\n",
		},
		{
			name:    "a plan line at line 100",
			content: "---\n" + strings.Repeat("x\n", 99) + "plan:y\n---\n",
			isPlan:  true,
			errors:  []string{`2: front matter has to be a mapping, not "` + strings.Repeat("x ", 99) + `plan:y"`},
		},
		{
			name:    "a break above prose",
			content: "---\nSome notes: and more.\n\nratchet: 1\n",
		},
		{
			name:    "a break above a blank line",
			content: "---\n\nratchet: 1\n",
		},
		{
			name:    "a break above a heading",
			content: "---\n# Notes\n- [ ] a\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(tt.content))
			if p.IsPlan != tt.isPlan || !slices.Equal(errorsOf(p), tt.errors) {
				t.Errorf("IsPlan %v, errors %q\nwant %v, %q", p.IsPlan, errorsOf(p), tt.isPlan, tt.errors)
			}
			if !p.IsPlan && (p.Sections != nil || p.Findings != nil || p.Title != "") {
				t.Errorf("a document has %+v", p)
			}
		})
	}
}

func TestFrontMatterValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		lines []string
		want  []string
	}{
		{
			name:  "another near miss",
			lines: []string{"gate: [x]"},
			want:  []string{`4: front matter has an unknown key "gate"; did you mean "gates"?`},
		},
		{
			name:  "capitals",
			lines: []string{"Priority: P1"},
			want:  []string{`4: front matter has an unknown key "Priority"; did you mean "priority"?`},
		},
		{
			name:  "no near key",
			lines: []string{"colour: red"},
			want:  []string{`4: front matter has an unknown key "colour"`},
		},
		{
			name:  "repeated",
			lines: []string{"group: a", "group: b"},
			want:  []string{`5: front matter has the key "group" twice, first at line 4`},
		},
		{
			name:  "a list for text",
			lines: []string{"group: [a]"},
			want:  []string{`4: "group" has to be text, not a list`},
		},
		{
			name:  "text for a list",
			lines: []string{"repos: api"},
			want:  []string{`4: "repos" has to be a list, not "api"`},
		},
		{
			name:  "a list of lists",
			lines: []string{"repos:", "  - [a]", "depends_on:", "  - [b]"},
			want: []string{
				`5: an item of "repos" has to be text, not a list`,
				`7: an item of "depends_on" has to be text, not a list`,
			},
		},
		{
			name:  "a lower-case level",
			lines: []string{"priority: p1"},
			want:  []string{`4: "priority" has to be P0, P1, P2 or P3, not "p1"`},
		},
		{
			name:  "a number for a dependency",
			lines: []string{"depends_on: [081]"},
			want:  []string{`4: an item of "depends_on" has to be a plan ID, not "081"`},
		},
		{
			name: "gates",
			lines: []string{
				"repos: [api]", "gates:", `  - ""`, "  - run: '  '", "  - repo: api", "  - [a]", "  - {run: x, rn: y}", "  - run:",
			},
			want: []string{
				`6: an item of "gates" is empty`,
				`7: "run" is empty`,
				`8: an item of "gates" has no "run" key`,
				`9: an item of "gates" has to be text, not a list`,
				`10: an item of "gates" has an unknown key "rn"; did you mean "run"?`,
				`11: "run" has no value`,
			},
		},
		{
			name:  "the order of the file",
			lines: []string{"zzz: 1", "group: [a]", "yyy: 1"},
			want: []string{
				`4: front matter has an unknown key "zzz"`,
				`5: "group" has to be text, not a list`,
				`6: front matter has an unknown key "yyy"`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(matter(append([]string{"ratchet: 1", "plan: p-1234abcd"}, tt.lines...)...)))
			if got := errorsOf(p); !slices.Equal(got, tt.want) {
				t.Errorf("errors:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestUnknownKeys(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-2/1")
	testutil.Covers(t, "FMT-2/2")
	testutil.Covers(t, "FMT-2/3")

	for _, tt := range []struct {
		line string
		want string
	}{
		{
			line: "gate: [x]",
			want: `4: front matter has an unknown key "gate"; did you mean "gates"?`,
		},
		{
			line: "Priority: P1",
			want: `4: front matter has an unknown key "Priority"; did you mean "priority"?`,
		},
		{
			line: "colour: red",
			want: `4: front matter has an unknown key "colour"`,
		},
	} {
		t.Run(tt.line, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(matter("ratchet: 1", "plan: p-1234abcd", tt.line)))
			if got := errorsOf(p); !slices.Equal(got, []string{tt.want}) {
				t.Errorf("errors %q, want %q", got, tt.want)
			}
		})
	}
}

// A plan with an error still gives what could be read.
func TestAPlanWithAnErrorIsStillParsed(t *testing.T) {
	t.Parallel()

	p := plan.Parse([]byte(matter("ratchet: 1", "plan: p-1234abcd", "priority: p1", "group: a", "gates: [make, '']", "repos: [api]") +
		"# Title\n\n## Step\n\n- [ ] a\n"))
	if len(p.Errors) != 2 || p.ID != "p-1234abcd" || p.Group != "a" || p.Priority != "" || p.Title != "Title" ||
		len(p.Gates) != 1 || len(p.Steps()) != 1 {
		t.Errorf("plan %+v, errors %q", p, errorsOf(p))
	}
}

func TestFormatVersion(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-1/7")

	tests := []struct {
		value string
		want  string
	}{
		{
			value: "0",
			want:  `2: "ratchet" has to be a format version from 1, not 0`,
		},
		{
			value: "one",
			want:  `2: "ratchet" has to be a whole number without quotes, not "one"`,
		},
		{
			value: `"1"`,
			want:  `2: "ratchet" has to be a whole number without quotes, not "1"`,
		},
		{
			value: "1.0",
			want:  `2: "ratchet" has to be a whole number without quotes, not "1.0"`,
		},
		{
			value: "01",
			want:  `2: "ratchet" has to be a whole number without quotes, not "01"`,
		},
		{
			value: "0x1",
			want:  `2: "ratchet" has to be a whole number without quotes, not "0x1"`,
		},
		{
			value: "-1",
			want:  `2: "ratchet" has to be a whole number without quotes, not "-1"`,
		},
		{
			value: "99999999999999999999",
			want:  `2: "ratchet" has to be a whole number without quotes, not "99999999999999999999"`,
		},
		{
			value: "!!int 1",
			want:  `2: "ratchet" has a YAML tag, which is not supported; quote a value that starts with !`,
		},
		{
			value: "[1]",
			want:  `2: "ratchet" has to be a whole number without quotes, not a list`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(matter("ratchet: "+tt.value, "plan: p-1234abcd")))
			if got := errorsOf(p); !slices.Equal(got, []string{tt.want}) || p.Version != 0 {
				t.Errorf("version %d, errors %q, want %q", p.Version, got, tt.want)
			}
		})
	}
}

// A newer format can have keys and values that look wrong to this one.
func TestANewerVersionIsTheOnlyError(t *testing.T) {
	t.Parallel()

	p := plan.Parse([]byte(matter("priority: urgent", "ratchet: 2", "lanes: 3", "--- # c", "x: 1") + "## Step\n\n- [ ] a\n"))
	want := []string{"3: the plan is format version 2, and this ratchet reads version 1"}
	if got := errorsOf(p); !slices.Equal(got, want) || p.Version != 2 || len(p.Steps()) != 1 {
		t.Errorf("version %d, errors %q, want %q", p.Version, got, want)
	}
}

func TestPlanIDs(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"p-1234abc", "p-1234abcde", "p-1234ABCD", "s-1234abcd", "xp-1234abcd", "p-1234abcg", "1234"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(matter("ratchet: 1", "plan: "+id)))
			want := []string{fmt.Sprintf(`3: "plan" has to be p- and 8 lowercase hex characters, not %q`, id)}
			if got := errorsOf(p); !slices.Equal(got, want) || p.ID != "" {
				t.Errorf("ID %q, errors %q, want %q", p.ID, got, want)
			}
		})
	}
}
