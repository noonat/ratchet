package plan_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// The front matter of these tests is 5 lines, so a body starts on line 6.
var oneRepoPrefix = matter("ratchet: 1", "plan: p-1234abcd", "repos: [api]")

const twoReposPrefix = "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api, web]\n---\n"

// stepWith is a step titled Step whose block holds the lines, the first of
// which is two lines below the heading.
func stepWith(lines ...string) string {
	return "## Step\n\n```ratchet\n" + strings.Join(lines, "\n") + "\n```\n\n- [ ] a\n"
}

// otherStep is stepWith under another title, so that two steps of one plan have
// two IDs.
func otherStep(lines ...string) string {
	return strings.Replace(stepWith(lines...), "## Step", "## Other", 1)
}

func problems(ps []plan.Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, fmt.Sprintf("%d: %s", p.Line, p.Message))
	}
	return out
}

// parse returns the plan and what Block returns for each of its steps.
func parse(content string) (p *plan.Plan, blocks []plan.Block, unknown [][]string) {
	p = plan.Parse([]byte(content))
	for _, step := range p.Steps() {
		block, why := p.Block(step)
		blocks = append(blocks, block)
		unknown = append(unknown, problems(why))
	}
	return p, blocks, unknown
}

func TestEveryKeyOfAStepBlock(t *testing.T) {
	t.Parallel()

	_, blocks, unknown := parse(twoReposPrefix + stepWith(
		"# a comment", // line 9
		"gates:",
		"  - {run: make check, repo: api}",
		"  - run: npm test",
		"    repo: web",
		"    dir: ./app",
		"    timeout: 1h30m",
		"acks:",
		"  - tearout-matched",
		"  - name: restarted",
		"    claim: The service was restarted.",
		"files: [api/invoices/export.go, web/./a//b.ts]",
		"reads:",
		"  - api/go.mod",
		"after_landing: true",
	))
	want := plan.Block{
		Line: 8,
		Gates: []plan.Gate{
			{
				Run:  "make check",
				Repo: "api",
				Line: 11,
			},
			{
				Run:     "npm test",
				Repo:    "web",
				Dir:     "./app",
				Timeout: 90 * time.Minute,
				Line:    12,
			},
		},
		Acks: []plan.Ack{{
			Name: "tearout-matched",
			Line: 17,
		}, {
			Name:  "restarted",
			Claim: "The service was restarted.",
			Line:  18,
		}},
		Files: []plan.Path{
			{
				Repo: "api",
				File: "invoices/export.go",
				Line: 20,
			},
			{
				Repo: "web",
				File: "a/b.ts",
				Line: 20,
			},
		},
		Reads: []plan.Path{{
			Repo: "api",
			File: "go.mod",
			Line: 22,
		}},
		AfterLanding: true,
	}
	if unknown[0] != nil || !reflect.DeepEqual(blocks[0], want) {
		t.Errorf("block %+v, errors %q\nwant %+v", blocks[0], unknown[0], want)
	}
}

func TestStepsWithNothingToDeclare(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"no block":         "## Step\n\n- [ ] a\n",
		"an empty block":   "## Step\n\n```ratchet\n```\n\n- [ ] a\n",
		"a comment":        stepWith("# nothing"),
		"empty lists":      stepWith("gates: []", "acks: []", "files: []", "reads: []", "after_landing: false"),
		"another language": "## Step\n\n```yaml\nkey: [x]\n```\n\n    ratchet\n\n```yaml\n{}\n```\n\n- [ ] a\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// None of these needs "repos".
			p, blocks, unknown := parse(frontPrefix + content)
			if p.Errors != nil || unknown[0] != nil || blocks[0].Gates != nil || blocks[0].Acks != nil || blocks[0].AfterLanding {
				t.Errorf("block %+v, errors %q %q", blocks[0], errorsOf(p), unknown[0])
			}
		})
	}
}

// Each error in a step block makes that step's gate unknown and no other
// (FMT-10).
func TestAnErrorInAStepBlock(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-2/4")

	tests := []struct {
		name  string
		lines []string
		want  []string
	}{
		{
			name:  "not YAML",
			lines: []string{"gates: a: b"},
			want:  []string{"9: the step block is not valid YAML: mapping values are not allowed in this context"},
		},
		{
			name:  "a second document",
			lines: []string{"acks: [a]", "---", "gates: [x]"},
			want:  []string{"10: the step block holds a second YAML document"},
		},
		{
			name:  "not a mapping",
			lines: []string{"- make"},
			want:  []string{"9: the step block has to be a mapping, not a list"},
		},
		{
			name:  "an unknown key",
			lines: []string{"gate: [x]"},
			want:  []string{`9: the step block has an unknown key "gate"; did you mean "gates"?`},
		},
		{
			name:  "a key twice",
			lines: []string{"acks: [a]", "acks: [b]"},
			want:  []string{`10: the step block has the key "acks" twice, first at line 9`},
		},
		{
			name:  "an empty command",
			lines: []string{"gates:", `  - run: ""`},
			want:  []string{`10: "run" is empty`},
		},
		{
			name:  "gates with no value",
			lines: []string{"gates:"},
			want:  []string{`9: "gates" has no value`},
		},
		{
			name:  "a tag",
			lines: []string{"gates:", "  - run: ! grep -q x f"},
			want:  []string{`10: "run" has a YAML tag, which is not supported; quote a value that starts with !`},
		},
		{
			name:  "an ack twice",
			lines: []string{"acks:", "  - a", "  - name: a"},
			want:  []string{`11: the step names the ack "a" twice`},
		},
		{
			name:  "an ack with no name",
			lines: []string{"acks: [{claim: x}]"},
			want:  []string{`9: an item of "acks" has no "name" key`},
		},
		{
			name:  "an unknown key of an ack",
			lines: []string{"acks: [{name: a, clam: x}]"},
			want:  []string{`9: an item of "acks" has an unknown key "clam"; did you mean "claim"?`},
		},
		{
			name:  "a blank ack",
			lines: []string{"acks: ['  ']"},
			want:  []string{`9: an item of "acks" is empty`},
		},
		{
			name:  "a blank name and claim",
			lines: []string{"acks: [{name: '', claim: ' '}]"},
			want:  []string{`9: "name" is empty`, `9: "claim" is empty`},
		},
		{
			name:  "yes",
			lines: []string{"after_landing: yes"},
			want:  []string{`9: "after_landing" has to be true or false, not "yes"`},
		},
		{
			name:  "a bare number of seconds",
			lines: []string{"gates: [{run: x, timeout: 90}]"},
			want:  []string{`9: "timeout" has to be a time above zero with its unit, such as 90s or 10m, not "90"`},
		},
		{
			name:  "no time at all",
			lines: []string{"gates: [{run: x, timeout: 0s}]"},
			want:  []string{`9: "timeout" has to be a time above zero with its unit, such as 90s or 10m, not "0s"`},
		},
		{
			name:  "a time below zero",
			lines: []string{"gates: [{run: x, timeout: -1s}]"},
			want:  []string{`9: "timeout" has to be a time above zero with its unit, such as 90s or 10m, not "-1s"`},
		},
		{
			name:  "no unit",
			lines: []string{"gates: [{run: x, timeout: soon}]"},
			want:  []string{`9: "timeout" has to be a time above zero with its unit, such as 90s or 10m, not "soon"`},
		},
		{
			name:  "a blank repo and dir",
			lines: []string{"gates: [{run: x, repo: '', dir: ' '}]"},
			want:  []string{`9: "repo" is empty`, `9: "dir" is empty`},
		},
		{
			name:  "an absolute dir",
			lines: []string{"gates: [{run: x, dir: /tmp}]"},
			want:  []string{`9: "dir" has to be a folder inside the repository, not "/tmp"`},
		},
		{
			name:  "a dir above",
			lines: []string{"gates: [{run: x, dir: a/../../b}]"},
			want:  []string{`9: "dir" has to be a folder inside the repository, not "a/../../b"`},
		},
		{
			name:  "a dir that is the parent",
			lines: []string{"gates: [{run: x, dir: ..}]"},
			want:  []string{`9: "dir" has to be a folder inside the repository, not ".."`},
		},
		{
			name:  "a blank path",
			lines: []string{"files: ['']"},
			want:  []string{`9: an item of "files" is empty`},
		},
		{
			name:  "an absolute path",
			lines: []string{"files: [/api/a]"},
			want:  []string{`9: "/api/a" is not a path inside a repository`},
		},
		{
			name:  "a path above",
			lines: []string{"reads: [api/../../a]"},
			want:  []string{`9: "api/../../a" is not a path inside a repository`},
		},
		{
			name:  "a path out of its repository",
			lines: []string{"reads: [api/../a]"},
			want:  []string{`9: "api/../a" is not a path inside a repository`},
		},
		{
			name:  "a repository alone",
			lines: []string{"files: [api, api/]"},
			want: []string{
				`9: "api" names no file: a path is a repository's name, a / and a file; the plan's repositories are api`,
				`9: "api" names no file: a path is a repository's name, a / and a file; the plan's repositories are api`,
			},
		},
		{
			name:  "several in the order of the file",
			lines: []string{"zzz: 1", "gates: ['']"},
			want: []string{
				`9: the step block has an unknown key "zzz"`, `10: an item of "gates" is empty`,
			},
		},
		{
			name:  "a path above a value",
			lines: []string{"files: [web/x]", "acks: ['']"},
			want: []string{
				`9: "web/x" does not start with the name of one of the plan's repositories; the plan's repositories are api`,
				`10: an item of "acks" is empty`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, blocks, unknown := parse(oneRepoPrefix + stepWith(tt.lines...) + "\n" + otherStep("gates: [make]"))
			if p.Errors != nil || p.AboveSteps != nil || len(blocks) != 2 {
				t.Fatalf("plan %+v", p)
			}
			if !slices.Equal(unknown[0], tt.want) || blocks[0].Line != 0 || blocks[0].Gates != nil {
				t.Errorf("errors:\n%s\nwant:\n%s\nblock %+v", strings.Join(unknown[0], "\n"), strings.Join(tt.want, "\n"), blocks[0])
			}
			if unknown[1] != nil || len(blocks[1].Gates) != 1 {
				t.Errorf("the other step: %+v %q", blocks[1], unknown[1])
			}
		})
	}
}

// A file listed twice in one list changes nothing.
func TestAPathTwiceInOneList(t *testing.T) {
	t.Parallel()

	_, blocks, unknown := parse(oneRepoPrefix + stepWith("files: [api/a, api/a]", "reads: [api/b, api/b]"))
	if unknown[0] != nil || len(blocks[0].Files) != 2 {
		t.Errorf("block %+v, errors %q", blocks[0], unknown[0])
	}
}

func TestAFileInFilesAndReads(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-9/6")
	testutil.Covers(t, "LOC-2/3")

	_, _, unknown := parse(oneRepoPrefix + stepWith("files: [api/a/b]", "reads:", "  - api/c", "  - api/a//b"))
	equal(t, unknown[0], []string{`12: "api/a/b" is in both "files" and "reads"`})

	// The same path in two repositories is two files.
	_, _, unknown = parse(twoReposPrefix + stepWith("files: [api/a]", "reads: [web/a]"))
	if unknown[0] != nil {
		t.Errorf("errors %q", unknown[0])
	}
}

func TestAMisspelledKeyOfAGateInABlock(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-5/1")

	_, _, unknown := parse(oneRepoPrefix + stepWith("gates:", "  - run: a", "    tiemout: 1s"))
	equal(t, unknown[0], []string{`11: an item of "gates" has an unknown key "tiemout"; did you mean "timeout"?`})
}

func TestAYAMLErrorInABlockNamesTheLineOfTheFile(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/5")

	_, _, unknown := parse(oneRepoPrefix + stepWith("gates:", "  - run: a", "    repo: api", "   dir: c"))
	equal(t, unknown[0], []string{"12: the step block is not valid YAML: did not find expected '-' indicator"})
}

func TestTheRepositoriesOfAGate(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-9/4")
	testutil.Covers(t, "FMT-9/5")

	_, _, unknown := parse(twoReposPrefix + stepWith("gates:", "  - {run: a, repo: cli}", "  - b", "  - {run: c}", "  - {run: d, repo: web}"))
	equal(t, unknown[0], []string{
		`10: a gate's "repo" is "cli", which is not one of the plan's; the plan's repositories are api, web`,
		`11: the gate "b" needs a "repo", because the plan names more than one; the plan's repositories are api, web`,
		`12: the gate "c" needs a "repo", because the plan names more than one; the plan's repositories are api, web`,
	})

	// The plan's gates are checked in the same way, and an error in them is the
	// front matter's.
	p, _, unknown := parse(matter("ratchet: 1", "plan: p-1234abcd", "repos: [api, web]", "gates:", "  - a", "  - {run: b, repo: cli}") +
		stepWith("acks: [x]"))
	want := []string{
		`6: the gate "a" needs a "repo", because the plan names more than one; the plan's repositories are api, web`,
		`7: a gate's "repo" is "cli", which is not one of the plan's; the plan's repositories are api, web`,
	}
	equal(t, errorsOf(p), want)
	equal(t, unknown[0], want)
}

func TestTheRepositoryOfAPath(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-9/7")

	_, _, unknown := parse(oneRepoPrefix + stepWith("files: [invoices/export.go]", "reads: [main.go, ./api/a]"))
	equal(t, unknown[0], []string{
		`9: "invoices/export.go" does not start with the name of one of the plan's repositories; the plan's repositories are api`,
		`10: "main.go" does not start with the name of one of the plan's repositories; the plan's repositories are api`,
		`10: "./api/a" does not start with the name of one of the plan's repositories; the plan's repositories are api`,
	})
}

// "repos" is missing from the front matter, so the plan is unreadable, and it
// is said once.
func TestAPlanThatNeedsRepos(t *testing.T) {
	t.Parallel()

	needs := func(line int) []string {
		return []string{fmt.Sprintf(`%d: the plan has a gate or a path, so its front matter needs "repos" to name the repositories`, line)}
	}
	for _, tt := range []struct {
		name    string
		content string
		want    []string
	}{
		{
			name:    "a plan gate",
			content: matter("ratchet: 1", "plan: p-1234abcd", "gates: [a, b]") + stepWith("gates: [c]"),
			want:    needs(4),
		},
		{
			name:    "a step's gate",
			content: frontPrefix + stepWith("acks: [x]") + "\n" + otherStep("gates: [a]", "files: [api/a]"),
			want:    needs(16),
		},
		{
			name:    "files",
			content: frontPrefix + stepWith("files: [api/a]"),
			want:    needs(8),
		},
		{
			name:    "reads",
			content: frontPrefix + stepWith("reads: [api/a]"),
			want:    needs(8),
		},
		{
			name:    "an empty list",
			content: matter("ratchet: 1", "plan: p-1234abcd", "repos: []") + stepWith("gates: [a]"),
			want:    needs(9),
		},
		{
			name:    "a repos that cannot be read",
			content: matter("ratchet: 1", "plan: p-1234abcd", "repos: api") + stepWith("gates: [a]", "files: [web/a]"),
			want:    []string{`4: "repos" has to be a list, not "api"`},
		},
		{
			// The names that could be read are not all of them.
			name:    "a repos read in part",
			content: matter("ratchet: 1", "plan: p-1234abcd", "repos: [api, [web]]") + stepWith("gates: [{run: a, repo: web}]", "files: [web/a]"),
			want:    []string{`4: an item of "repos" has to be text, not a list`},
		},
		{
			name:    "a name listed twice",
			content: matter("ratchet: 1", "plan: p-1234abcd", "repos: [api, api]", "gates: [{run: a, repo: web}]") + stepWith(),
			want:    []string{`4: "repos" names "api" twice`},
		},
		{
			name:    "repos with no value",
			content: matter("ratchet: 1", "plan: p-1234abcd", "repos:") + stepWith("gates: [a]"),
			want:    []string{`4: "repos" has no value`},
		},
		{
			name:    "an unclosed front matter",
			content: "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\n\n" + stepWith("gates: [a]"),
			want:    []string{"1: front matter is not closed: it needs a second --- line"},
		},
		{
			name:    "front matter that is text",
			content: matter("ratchet:1") + stepWith("gates: [a]"),
			want:    []string{`2: front matter has to be a mapping, not "ratchet:1"`},
		},
		{
			name:    "repos in a second document",
			content: matter("ratchet: 1", "plan: p-1234abcd", "--- # c", "repos: [api]") + stepWith("gates: [a]"),
			want:    []string{"4: front matter holds a second YAML document"},
		},
		{
			name:    "front matter that does not parse",
			content: matter("repos: [a") + stepWith("gates: [a]"),
			want:    []string{"2: front matter is not valid YAML: did not find expected ',' or ']'"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, _, unknown := parse(tt.content)
			equal(t, errorsOf(p), tt.want)
			for i, why := range unknown {
				if !slices.Equal(why, tt.want) {
					t.Errorf("step %d has %q, want %q", i+1, why, tt.want)
				}
			}
		})
	}
}

// Without "repos", a repository's name alone is still no file, which is the
// step's own error.
func TestARepositoryAloneInAPlanWithNoRepos(t *testing.T) {
	t.Parallel()

	_, _, unknown := parse(frontPrefix + stepWith("files: [api]"))
	equal(t, unknown[0], []string{
		`8: the plan has a gate or a path, so its front matter needs "repos" to name the repositories`,
		`8: "api" names no file: a path is a repository's name, a / and a file`,
	})
}

// The rows of FMT-10.
func TestWhereAStepBlockIs(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-9/3")

	const fence = "```ratchet\ngates: [x]\n```\n"
	const late = "a step block comes before the step's first todo"
	const second = "the step has a second step block"
	const above = "a step block above the first step belongs to no step, so no step's gate is known"
	const outsideSuffix = " block-outside-step: a step block in a section with no todo belongs to no step, so its gates never run"
	tests := []struct {
		name string
		body string
		// steps holds what makes each step's gate unknown, "" for one known.
		steps    []string
		above    []string
		findings []string
	}{
		{
			name:  "after the first todo",
			body:  "## A\n\n- [ ] a\n\n" + fence + "\n## B\n\n- [ ] b\n",
			steps: []string{"10: " + late, ""},
		},
		// Comparing with the step's last todo would take this one.
		{
			name:  "between two todos",
			body:  "## A\n\n- [ ] a\n\n" + fence + "\n- [ ] b\n",
			steps: []string{"10: " + late},
		},
		{
			name:  "in the first todo's item",
			body:  "## A\n\n- [ ] a\n\n  ```ratchet\n  ```\n",
			steps: []string{"10: " + late},
		},
		{
			name:  "a second block",
			body:  "## A\n\n" + fence + "\n```ratchet\nnope: 1\n```\n\n- [ ] a\n\n## B\n\n- [ ] b\n",
			steps: []string{"12: " + second, ""},
		},
		{
			name:  "a third after the todo",
			body:  "## A\n\n- [ ] a\n\n" + fence + "\n" + fence,
			steps: []string{"10: " + late + " | 14: " + late},
		},
		{
			name:  "words after ratchet",
			body:  "## A\n\n```ratchet yaml\ngates: [x]\n```\n\n- [ ] a\n\n## B\n\n- [ ] b\n",
			steps: []string{`8: a step block's fence says ratchet and nothing else, not "ratchet yaml"`, ""},
		},
		{
			name:  "a capital",
			body:  "## A\n\n~~~Ratchet\n~~~\n\n- [ ] a\n",
			steps: []string{`8: a step block's fence says ratchet and nothing else, not "Ratchet"`},
		},
		{
			name:  "in a list above the todos",
			body:  "## A\n\n- note\n\n  ```ratchet\n  nope: 1\n  ```\n\n- [ ] a\n",
			steps: []string{`11: the step block has an unknown key "nope"`},
		},
		{
			name:  "above the first step, outside any section",
			body:  "# T\n\n" + fence + "\n## A\n\n- [ ] a\n\n## B\n\n- [ ] b\n",
			steps: []string{"8: " + above, "8: " + above},
			above: []string{"8: " + above},
		},
		{
			name:  "in a section above the first step",
			body:  "## Notes\n\n> ```ratchet\n> ```\n\n## A\n\n- [ ] a\n",
			steps: []string{"8: " + above},
			above: []string{"8: " + above},
		},
		{
			// It is not read, so what is wrong in it is not looked for.
			name:  "above the first step with errors",
			body:  "```ratchet yaml\n: [\n```\n\n## A\n\n- [ ] a\n",
			steps: []string{"6: " + above},
			above: []string{"6: " + above},
		},
		{
			name:  "no steps at all",
			body:  "## Notes\n\n" + fence,
			above: []string{"8: " + above},
		},
		{
			name:     "in a section with no todo",
			body:     "## A\n\n- [ ] a\n\n## Later\n\n" + fence + "\n## B\n\n- [ ] b\n",
			steps:    []string{"", ""},
			findings: []string{"12" + outsideSuffix},
		},
		{
			name:     "in a section whose todo is mistyped",
			body:     "## A\n\n- [ ] a\n\n## Later\n\n" + fence + "\n- [?] b\n",
			steps:    []string{""},
			findings: []string{unknown(16, "?"), "12" + outsideSuffix},
		},
		{
			name:  "in the Decisions section",
			body:  "## A\n\n- [ ] a\n\n## Decisions\n\n```ratchet yaml\n```\n\n" + fence,
			steps: []string{""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, _, why := parse(oneRepoPrefix + tt.body)
			var steps []string
			for _, step := range why {
				steps = append(steps, strings.Join(step, " | "))
			}
			equal(t, steps, tt.steps)
			equal(t, problems(p.AboveSteps), tt.above)
			var findings []string
			for _, f := range p.Findings {
				findings = append(findings, fmt.Sprintf("%d %s: %s", f.Line, f.Code, f.Message))
			}
			equal(t, findings, tt.findings)
			// Work on todos goes on: the plan can be read.
			if p.Errors != nil {
				t.Errorf("plan errors %q", errorsOf(p))
			}
		})
	}
}

// A newer format can place and write its blocks in other ways.
func TestBlocksOfANewerVersion(t *testing.T) {
	t.Parallel()

	p, _, unknown := parse(matter("ratchet: 2", "plan: p-1234abcd", "gates: [a]") + "```ratchet\n```\n\n" + stepWith("lanes: 1", "gates: [a]"))
	want := []string{"2: the plan is format version 2, and this ratchet reads version 1"}
	equal(t, errorsOf(p), want)
	equal(t, unknown[0], want)
	if p.AboveSteps != nil || p.Findings != nil || p.Steps()[0].Errors != nil {
		t.Errorf("plan %+v", p)
	}
}

// unclosed is the error for a block with no end of its own.
func unclosed(line int, what string) string {
	return fmt.Sprintf("%d: the block that opens at line %d has no %s, so where it ends is a guess; add one", line, line, what)
}

// A fence ends where the list or quote around it does, so a line without its
// > or indentation cuts a gate off, and what is left can be valid YAML. A fence
// or comment left open in a list item or a quote takes in the todos below it.
func TestAnUnclosedBlock(t *testing.T) {
	t.Parallel()

	const stepPrefix = "## A\n\n- [ ] a\n\n"
	const belowSuffix = "\n  x\n\n  - [ ] nested\n\n- [ ] b\n"
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "a quote that ends early",
			body: "## A\n\n> ```ratchet\n> gates:\n>   - make build\n  - make test\n> ```\n\n- [ ] a\n",
			// The last line opens a quote of its own, with a fence.
			want: []string{unclosed(8, "closing line"), unclosed(12, "closing line")},
		},
		{
			name: "a list item that ends early",
			body: "## A\n\n- note:\n\n  ```ratchet\n  gates:\n    - make build\n- make test\n\n- [ ] a\n",
			want: []string{unclosed(10, "closing line")},
		},
		{
			name: "nothing left in the item",
			body: "## A\n\n- ```ratchet\ngates: [make]\n\n- [ ] a\n",
			want: []string{unclosed(8, "closing line")},
		},
		{
			name: "at the top level",
			body: "## A\n\n```ratchet\ngates: [make]\n\n## B\n\n- [ ] a\n",
			want: []string{unclosed(8, "closing line")},
		},
		{
			name: "a fence in a todo",
			body: stepPrefix + "  ```sh" + belowSuffix,
			want: []string{unclosed(10, "closing line")},
		},
		{
			name: "tildes in a todo",
			body: stepPrefix + "  ~~~sh" + belowSuffix,
			want: []string{unclosed(10, "closing line")},
		},
		{
			name: "a comment in a todo",
			body: stepPrefix + "  <!-- x" + belowSuffix,
			want: []string{unclosed(10, "end marker")},
		},
		{
			name: "a fence in a note",
			body: stepPrefix + "- note\n\n  ```sh" + belowSuffix,
			want: []string{unclosed(12, "closing line")},
		},
		{
			name: "a fence in a quote",
			body: stepPrefix + "> ```sh\n> x\n\n- [ ] b\n",
			want: []string{unclosed(10, "closing line")},
		},
		{
			name: "a comment in a quote",
			body: stepPrefix + "> <!--\n\n- [ ] b\n",
			want: []string{unclosed(10, "end marker")},
		},
		{
			name: "an empty fence at the end",
			body: stepPrefix + "- ```\n",
			want: []string{unclosed(10, "closing line")},
		},
		{
			name: "the record",
			body: stepPrefix + "## Record\n\n```ratchet-record\n",
			want: []string{unclosed(12, "closing line")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := plan.Parse([]byte(oneRepoPrefix + tt.body))
			if got := errorsOf(p); !slices.Equal(got, tt.want) {
				t.Errorf("errors %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTextThatIsNotUTF8(t *testing.T) {
	t.Parallel()

	const bad = "%d: the line is not valid UTF-8 text"
	tests := []struct {
		name    string
		content string
		line    int
	}{
		{
			name:    "prose",
			content: frontPrefix + "## A\n\n\xff\n\n- [ ] a\n",
			line:    7,
		},
		{
			name:    "a todo",
			content: frontPrefix + "## A\r\n\r\n- [ ] a\xc3\r\n",
			line:    7,
		},
		{
			name:    "code",
			content: frontPrefix + "```\n\n\xed\xa0\x80\n```\n",
			line:    7,
		},
		{
			name:    "the first of two",
			content: frontPrefix + "\xff\n\xff\n",
			line:    5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			equal(t, errorsOf(plan.Parse([]byte(tt.content))), []string{fmt.Sprintf(bad, tt.line)})
		})
	}
	// The replacement character is text like any other, and a document is not
	// Ratchet's to refuse.
	for _, content := range []string{frontPrefix + "\ufffd\n", "# Notes\n\xff\n"} {
		if p := plan.Parse([]byte(content)); p.Errors != nil {
			t.Errorf("%q: errors %q", content, errorsOf(p))
		}
	}
}

// A block meant as a step block and misspelled would be code that nothing
// reads.
func TestAMisspelledFence(t *testing.T) {
	t.Parallel()

	for _, info := range []string{"rachet", "ratchet:", "ratchet,yaml", "{ratchet}", "ratchets", "Ratchet", "ratchet-yaml", "ratchet_yaml", ".ratchet", "ratchte", "yaml ratchet", "md {Ratchet}"} {
		t.Run(info, func(t *testing.T) {
			t.Parallel()
			_, _, unknown := parse(oneRepoPrefix + "## A\n\n```" + info + "\ngates: [x]\n```\n\n- [ ] a\n")
			equal(t, unknown[0], []string{fmt.Sprintf("8: a step block's fence says ratchet and nothing else, not %q", info)})
		})
	}
	for _, info := range []string{"rachit", "yaml ratchets", "sh", ""} {
		t.Run("not "+info, func(t *testing.T) {
			t.Parallel()
			p, blocks, unknown := parse(oneRepoPrefix + "## A\n\n```" + info + "\nkey: [x]\n```\n\n- [ ] a\n")
			if p.Errors != nil || unknown[0] != nil || blocks[0].Line != 0 {
				t.Errorf("errors %q %q, block %+v", errorsOf(p), unknown[0], blocks[0])
			}
		})
	}
}

// A block that the file's author forgot to close takes the next fence's opening
// as its content, and that fence's closing line as its own.
func TestAFenceThatIsReadAsOtherText(t *testing.T) {
	t.Parallel()

	const hidden = "this line opens a ratchet fence, and is read as other text; " +
		"close the block before it, or show an example inside a longer fence"
	const stepPrefix = "## A\n\n- [ ] a\n\n"
	left := func(line, outer int) string {
		return fmt.Sprintf("%d: this line opens a fence inside the block that opens at line %d, "+
			"which was not closed before it; close that block, or give it a longer fence", line, outer)
	}
	const row = `{"at":"2026-12-21T09:14:40Z","event":"park","by":"user","reason":"x"}`
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "a step block in a fence",
			body: "## A\n\n```sh\nx\n\n```ratchet\ngates: [make]\n```\n\n- [ ] a\n",
			want: []string{left(10, 7)},
		},
		{
			name: "the record in a fence",
			body: stepPrefix + "```sh\nx\n\n## Record\n\n```ratchet-record\n" + row + "\n```\n",
			want: []string{left(14, 9)},
		},
		{
			name: "after a step",
			body: stepPrefix + "```sh\nx\n\n## B\n\n```ratchet\n```\n\n- [ ] b\n",
			want: []string{left(14, 9)},
		},
		{
			name: "in a shorter fence",
			body: stepPrefix + "```\n````ratchet\n```\n",
			want: []string{left(10, 9)},
		},
		{
			name: "in a paragraph",
			body: stepPrefix + "Text\n14. ```ratchet\n",
			want: []string{"10: " + hidden},
		},
		{
			name: "in a quote's fence",
			body: stepPrefix + "> ~~~\n> ~~~ratchet\n> ~~~\n",
			want: []string{left(10, 9)},
		},
		{
			name: "a step between two blocks",
			body: stepPrefix + "```sh\nx\n\n## B\n\n- [ ] b\n\n```go\ny\n```\n",
			want: []string{left(16, 9)},
		},
		{
			name: "a block in a list after one left open",
			body: stepPrefix + "```sh\n\n- ```go\n  ```\n",
			want: []string{left(11, 9)},
		},
		{
			name: "indented by three",
			body: stepPrefix + "```sh\n   ```go\n```\n",
			want: []string{left(10, 9)},
		},
		{
			name: "indented by four",
			body: stepPrefix + "```sh\n    ```go\n```\n",
		},
		{
			name: "quoted in a block",
			body: stepPrefix + "```md\n> ```go\n> ```\n```\n",
		},
		{
			name: "no info string",
			body: stepPrefix + "````md\n```\n````\n",
		},
		{
			name: "no info string after a list marker",
			body: stepPrefix + "```md\n- ```\n```\n",
		},
		{
			name: "a longer fence around another",
			body: stepPrefix + "````md\n```go\n```\n````\n",
		},
		{
			name: "the other character around another",
			body: stepPrefix + "~~~md\n```go\n```\n~~~\n",
		},
		{
			name: "a code span in a block",
			body: stepPrefix + "```md\n```go``` is a span\n```\n",
		},
		{
			name: "a longer fence",
			body: stepPrefix + "````md\n```ratchet\n```\n````\n",
		},
		{
			name: "the other character",
			body: stepPrefix + "~~~md\n```ratchet\n~~~\n",
		},
		{
			name: "the other character again",
			body: stepPrefix + "```md\n~~~ratchet\n```\n",
		},
		{
			name: "a longer fence in a list",
			body: stepPrefix + "- ````\n  > ```ratchet-record\n  ````\n",
		},
		{
			name: "indented code",
			body: stepPrefix + "Text.\n\n    ```ratchet\n",
		},
		{
			name: "a comment",
			body: stepPrefix + "<!--\n```ratchet\n-->\n",
		},
		{
			name: "a code span",
			body: stepPrefix + "```ratchet``` is the fence.\n",
		},
		{
			name: "another language",
			body: stepPrefix + "```sh\n```go\n```\n",
			want: []string{left(10, 9)},
		},
		{
			// The fence is the other character, and is not closed.
			name: "in an open fence",
			body: stepPrefix + "~~~\n```ratchet\n",
			want: []string{unclosed(9, "closing line")},
		},
		{
			name: "an open fence",
			body: stepPrefix + "```sh\nx\n",
			want: []string{unclosed(9, "closing line")},
		},
		{
			name: "an open fence with nothing in it",
			body: stepPrefix + "```\n",
			want: []string{unclosed(9, "closing line")},
		},
		{
			name: "an open comment",
			body: stepPrefix + "<!--\n## B\n\n- [ ] b\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "an open script",
			body: stepPrefix + "<script>\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "an open instruction",
			body: stepPrefix + "<?php\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "an open declaration",
			body: stepPrefix + "<!DOCTYPE\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "an open CDATA",
			body: stepPrefix + "<![CDATA[\n",
			want: []string{unclosed(9, "end marker")},
		},
		// Each kind has its own end marker, and a > alone is not it.
		{
			name: "a > in an open comment",
			body: stepPrefix + "<!-- a > b\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "a > in an open instruction",
			body: stepPrefix + "<?php a->b\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "a > in open CDATA",
			body: stepPrefix + "<![CDATA[ a > b\n",
			want: []string{unclosed(9, "end marker")},
		},
		{
			name: "a comment on the last line",
			body: stepPrefix + "<!-- x -->",
		},
		{
			name: "a comment on a line",
			body: stepPrefix + "<!-- x -->\n",
		},
		{
			name: "a comment over lines",
			body: stepPrefix + "<!--\nx -->\n",
		},
		{
			name: "a script",
			body: stepPrefix + "<script>\n</SCRIPT>\n",
		},
		{
			name: "a tag that needs no end",
			body: stepPrefix + "<div>\n",
		},
		{
			name: "a fence in a list",
			body: stepPrefix + "- ```\n  x\n",
			want: []string{unclosed(9, "closing line")},
		},
		{
			name: "a comment in a quote",
			body: stepPrefix + "> <!--\n",
			want: []string{unclosed(9, "end marker")},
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

// The Decisions case is read before the one for a block above the first step.
func TestABlockInADecisionsSectionIsNoBlockAboveTheFirstStep(t *testing.T) {
	t.Parallel()

	p := plan.Parse([]byte(frontPrefix + "## Decisions\n\n```ratchet\ngates: [make]\n```\n\n## One\n\n- [ ] a\n"))
	if len(p.Errors) > 0 || len(p.AboveSteps) > 0 || len(p.Findings) > 0 {
		t.Errorf("%v, %v, %v", p.Errors, p.AboveSteps, p.Findings)
	}
}

// No item of the Decisions section is a todo, so a mark there that is not a
// checkbox is not warned about. It is in any other section.
func TestAnUnknownMarkInADecisionsSection(t *testing.T) {
	t.Parallel()

	marksSuffix := "- [?] whether to keep it\n- [1] the first source\n- [] x\n- [u]: x.md\n\n  [ ] a\n"
	for title, want := range map[string]int{"Decisions": 0, "Notes": 4} {
		p := plan.Parse([]byte(frontPrefix + "## One\n\n- [ ] a\n\n## " + title + "\n\n" + marksSuffix))
		n := 0
		for _, f := range p.Findings {
			if f.Code == api.FindingCodeUnknownMark {
				n++
			}
		}
		if n != want {
			t.Errorf("%s: %d unknown marks, want %d: %v", title, n, want, p.Findings)
		}
	}
}
