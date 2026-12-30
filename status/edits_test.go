package status_test

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

func hashes(t *testing.T, content string) status.Hashes {
	t.Helper()
	got, err := status.Hash(plan.Parse([]byte(content)))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// outcome is the approval of a ready plan after an edit (STA-6).
type outcome string

const (
	outcomeChanged outcome = "changed since ready"
	outcomeEdited  outcome = "edited since ready"
	outcomeReady   outcome = "ready"
)

// The sections of the plan that the edits are made to. Three and Four have the
// same block, and Five and Six none.
const (
	stepOne = "## One\n\n```ratchet\n# What One needs.\ngates:\n  - {run: make lint, repo: web}\nacks:\n  - {name: seen, claim: It was seen.}\n" +
		"files: [api/a.go]\nreads: [api/b.go]\nafter_landing: false\n```\n\n- [ ] do the first thing\n- [ ] do the second thing\n\n"
	stepTwo   = "## Two\n\n```ratchet\nacks: [other]\n```\n\n- [ ] a third\n\n"
	stepThree = "## Three\n\n```ratchet\nacks: [same]\n```\n\n- [ ] a fourth\n\n"
	stepFour  = "## Four\n\n```ratchet\nacks: [same]\n```\n\n- [ ] a fifth\n\n"
	stepFive  = "## Five\n\n- [ ] a sixth\n\n"
	stepSix   = "## Six\n\n- [ ] a seventh\n\n"
)

const approved = "---\nratchet: 1\nplan: p-1234abcd\npriority: P1\ngroup: billing\nrepos: [api, web]\n" +
	"gates:\n  - {run: make check, repo: api} # the suite\ndepends_on:\n  - p-00000001 # First\n---\n\n# Title\n\n" +
	"Some prose with *stress*, **weight**, ~~gone~~, `code`, a [link](a.md \"T\"),\n" +
	"an ![image](p.png \"P\") and <span>html</span>.\n\n" +
	stepOne + stepTwo + stepThree + stepFour + stepFive + stepSix +
	"## Notes\n\n1. one\n2. two\n\n| A | B |\n|---|---|\n| c | d |\n\n> quoted\n\n---\n\n```sh\nmake all\n```\n\n<div>\nraw\n</div>\n\n" +
	"## Decisions\n\nChosen.\n"

// edit is one replacement in the approved plan.
type edit struct {
	name string
	old  string
	new  string
	want outcome
}

func check(t *testing.T, edits ...edit) {
	t.Helper()
	before := hashes(t, approved)
	for _, e := range edits {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			if strings.Count(approved, e.old) != 1 {
				t.Fatalf("%q is not in the plan once", e.old)
			}
			after := hashes(t, strings.Replace(approved, e.old, e.new, 1))
			got := outcomeReady
			switch {
			case after.Contract != before.Contract:
				got = outcomeChanged
			case after.Text != before.Text:
				got = outcomeEdited
			}
			if got != e.want {
				t.Errorf("%s, want %s", got, e.want)
			}
		})
	}
}

func TestAStepsDeclarationsAreInTheContract(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/1")

	check(
		t,
		edit{name: "a gate", old: "make lint", new: "make vet", want: outcomeChanged},
		edit{name: "a gate's repository", old: "make lint, repo: web", new: "make lint, repo: api", want: outcomeChanged},
		edit{name: "a gate's timeout", old: "repo: web}", new: "repo: web, timeout: 1m}", want: outcomeChanged},
		edit{name: "an ack's name", old: "name: seen", new: "name: heard", want: outcomeChanged},
		edit{name: "an ack's claim", old: "It was seen.", new: "It was not.", want: outcomeChanged},
		edit{name: "a file", old: "api/a.go", new: "api/c.go", want: outcomeChanged},
		edit{name: "a file read", old: "api/b.go", new: "api/d.go", want: outcomeChanged},
		edit{name: "after_landing", old: "after_landing: false", new: "after_landing: true", want: outcomeChanged},
		edit{name: "after_landing left out", old: "after_landing: false\n", new: "", want: outcomeChanged},
		edit{name: "an empty list added", old: "acks: [other]", new: "acks: [other]\ngates: []", want: outcomeChanged},
		edit{name: "the same value quoted", old: "make lint", new: `"make lint"`, want: outcomeReady},
		edit{name: "the keys of a gate in another order", old: "{run: make lint, repo: web}", new: "{repo: web, run: make lint}", want: outcomeReady},
		edit{name: "a list written as a block", old: "files: [api/a.go]", new: "files:\n  - api/a.go", want: outcomeReady},
	)
}

func TestABlockThatCannotBeReadChangesTheContractUntilItIsFixed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/2")

	check(
		t,
		edit{name: "a YAML error", old: "acks: [other]", new: "acks: [other", want: outcomeChanged},
		edit{name: "a key that is no key", old: "acks: [other]", new: "ack: [other]", want: outcomeChanged},
		edit{name: "the error fixed with other spacing", old: "acks: [other]", new: "acks:   [ other ]", want: outcomeReady},
	)
	broken := func(yaml string) status.Hashes {
		return hashes(t, strings.Replace(approved, "acks: [other]", yaml, 1))
	}
	if broken("acks: [other").Contract == broken("acks: [another").Contract {
		t.Error("two blocks that cannot be read and differ have one contract hash")
	}
}

func TestTheFrontMattersGatesAndReposAreInTheContract(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/3")

	check(
		t,
		edit{name: "a gate", old: "make check", new: "make test", want: outcomeChanged},
		edit{name: "a gate added", old: "gates:\n  - {run: make check", new: "gates:\n  - {run: make, repo: api}\n  - {run: make check", want: outcomeChanged},
		edit{name: "a repository added", old: "repos: [api, web]", new: "repos: [api, web, docs]", want: outcomeChanged},
		edit{name: "the repositories in another order", old: "repos: [api, web]", new: "repos: [web, api]", want: outcomeChanged},
		edit{name: "the repositories on two lines", old: "repos: [api, web]", new: "repos:\n  - api\n  - web", want: outcomeReady},
		edit{name: "the version's place", old: "ratchet: 1\nplan: p-1234abcd", new: "plan: p-1234abcd\nratchet: 1", want: outcomeReady},
		edit{name: "the plan's ID", old: "plan: p-1234abcd", new: "plan: p-1234abce", want: outcomeReady},
	)
}

func TestTheDependenciesAreInTheContract(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/4")

	check(
		t,
		edit{name: "added", old: "- p-00000001 # First", new: "- p-00000001 # First\n  - p-00000002", want: outcomeChanged},
		edit{name: "removed", old: "depends_on:\n  - p-00000001 # First\n", new: "", want: outcomeChanged},
		edit{name: "replaced", old: "p-00000001", new: "p-00000002", want: outcomeChanged},
		edit{name: "written in brackets", old: "depends_on:\n  - p-00000001 # First", new: "depends_on: [p-00000001]", want: outcomeReady},
	)
}

func TestTheStepsAreInTheContract(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/5")

	check(
		t,
		edit{name: "a step added", old: stepSix, new: stepSix + "## Seven\n\n- [ ] more\n\n", want: outcomeChanged},
		edit{name: "a step removed", old: stepSix, new: "", want: outcomeChanged},
		edit{name: "a step whose todo is gone", old: "- [ ] a seventh", new: "a seventh", want: outcomeChanged},
		edit{name: "a section of prose added", old: stepSix, new: stepSix + "## Seven\n\nmore\n\n", want: outcomeEdited},
	)
}

func TestMovingAStepPastOneWithAnotherBlockChangesTheContract(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/6")

	check(
		t,
		edit{name: "two blocks that differ", old: stepOne + stepTwo, new: stepTwo + stepOne, want: outcomeChanged},
		edit{name: "a block and none", old: stepFour + stepFive, new: stepFive + stepFour, want: outcomeChanged},
	)
}

func TestMovingAStepPastOneWithTheSameBlockEditsTheText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/13")

	check(
		t,
		edit{name: "the same block", old: stepThree + stepFour, new: stepFour + stepThree, want: outcomeEdited},
		edit{name: "no block", old: stepFive + stepSix, new: stepSix + stepFive, want: outcomeEdited},
	)
}

func TestWordsOfTheTextEditIt(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/7")

	check(
		t,
		edit{name: "a word of prose", old: "Some prose", new: "Some words", want: outcomeEdited},
		edit{name: "the plan's title", old: "# Title", new: "# Heading", want: outcomeEdited},
		edit{name: "a step's title", old: "## One", new: "## First", want: outcomeEdited},
		edit{name: "a todo's words", old: "do the first thing", new: "do the first task", want: outcomeEdited},
		edit{name: "the case of a word", old: "Some prose", new: "some prose", want: outcomeEdited},
		edit{name: "more space between words", old: "Some prose", new: "Some   prose", want: outcomeReady},
		edit{name: "a title underlined", old: "# Title", new: "Title\n=====", want: outcomeReady},
		edit{name: "a title's level", old: "# Title", new: "### Title", want: outcomeEdited},
	)
}

func TestAddingATodoEditsTheText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/8")

	check(
		t,
		edit{name: "a todo added", old: "- [ ] a third", new: "- [ ] a third\n- [ ] one more", want: outcomeEdited},
		edit{name: "a todo's mark", old: "- [ ] a third", new: "- [x] a third", want: outcomeReady},
		edit{name: "a list marker", old: "- [ ] a third", new: "* [ ] a third", want: outcomeReady},
		edit{name: "a todo made an item", old: "- [ ] do the second thing", new: "- do the second thing", want: outcomeEdited},
	)
}

func TestALinksTargetEditsTheText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/9")

	check(
		t,
		edit{name: "a link's target", old: "(a.md \"T\")", new: "(b.md \"T\")", want: outcomeEdited},
		edit{name: "a link's title", old: "a.md \"T\"", new: "a.md \"U\"", want: outcomeEdited},
		edit{name: "a link's words", old: "[link]", new: "[reference]", want: outcomeEdited},
		edit{name: "an image's target", old: "(p.png", new: "(q.png", want: outcomeEdited},
		edit{name: "an image's title", old: "\"P\"", new: "\"Q\"", want: outcomeEdited},
		edit{name: "an image's description", old: "![image]", new: "![picture]", want: outcomeEdited},
		edit{name: "a link made plain text", old: "[link](a.md \"T\"),\n", new: "[link][d],\n", want: outcomeEdited},
		edit{name: "a title in single quotes", old: "a.md \"T\"", new: "a.md 'T'", want: outcomeReady},
	)
}

// A reference link says what an inline one does, wherever its definition is. A
// definition in the Decisions section is the one edit there that can change
// the text.
func TestLinkDefinitions(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/14")

	byName := strings.Replace(approved, "[link](a.md \"T\")", "[link][d]", 1)
	defined := func(where, target string) status.Hashes {
		return hashes(t, strings.Replace(byName, where, where+"\n[d]: "+target+" \"T\"\n\n", 1))
	}
	before := hashes(t, approved)
	for _, where := range []string{"# Title\n\n", "Chosen.\n"} {
		if got := defined(where, "a.md"); got != before {
			t.Errorf("defined after %q: %+v, want %+v", where, got, before)
		}
		got := defined(where, "b.md")
		if got.Contract != before.Contract || got.Text == before.Text {
			t.Errorf("another target after %q: %+v", where, got)
		}
	}
}

func TestMarkupChangesEditTheText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/10")

	check(
		t,
		edit{name: "a word made code", old: "Some prose", new: "Some `prose`", want: outcomeEdited},
		edit{name: "code made a word", old: "`code`", new: "code", want: outcomeEdited},
		edit{name: "a code span's text", old: "`code`", new: "`mode`", want: outcomeEdited},
		edit{name: "emphasis made strong", old: "*stress*", new: "**stress**", want: outcomeEdited},
		edit{name: "strikethrough dropped", old: "~~gone~~", new: "gone", want: outcomeEdited},
		edit{name: "inline HTML", old: "<span>", new: "<span a>", want: outcomeEdited},
		edit{name: "emphasis spelled otherwise", old: "*stress*", new: "_stress_", want: outcomeReady},
		edit{name: "strong spelled otherwise", old: "**weight**", new: "__weight__", want: outcomeReady},
		edit{name: "code in two backticks", old: "`code`", new: "``code``", want: outcomeReady},
	)
}

func TestALineOfACodeBlockEditsTheText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/11")

	check(
		t,
		edit{name: "a line", old: "make all", new: "make none", want: outcomeEdited},
		edit{name: "its indentation", old: "make all", new: "  make all", want: outcomeEdited},
		edit{name: "space inside it", old: "make all", new: "make  all", want: outcomeEdited},
		edit{name: "a line added", old: "make all\n", new: "make all\n\n", want: outcomeEdited},
		edit{name: "the info string", old: "```sh", new: "```bash", want: outcomeEdited},
		edit{name: "a line of an HTML block", old: "raw", new: "  raw", want: outcomeEdited},
		edit{name: "the fence's characters", old: "```sh\nmake all\n```", new: "~~~sh\nmake all\n~~~", want: outcomeReady},
	)
}

func TestNestingATodoEditsTheText(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/12")

	check(t, edit{name: "deeper", old: "- [ ] do the second thing", new: "  - [ ] do the second thing", want: outcomeEdited})
}

// The rest of the blocks of the text, which no criterion lists.
func TestTheShapeOfTheTextIsInTheHash(t *testing.T) {
	t.Parallel()

	check(
		t,
		edit{name: "a numbered list's start", old: "1. one\n2. two", new: "2. one\n3. two", want: outcomeEdited},
		edit{name: "a numbered list made plain", old: "1. one\n2. two", new: "- one\n- two", want: outcomeEdited},
		edit{name: "its later numbers", old: "2. two", new: "7. two", want: outcomeReady},
		edit{name: "its delimiter", old: "1. one\n2. two", new: "1) one\n2) two", want: outcomeReady},
		edit{name: "a cell", old: "| c | d |", new: "| c | e |", want: outcomeEdited},
		edit{name: "an alignment", old: "|---|---|", new: "|---|--:|", want: outcomeEdited},
		edit{name: "a table's padding", old: "| c | d |", new: "|  c  |  d  |", want: outcomeReady},
		edit{name: "a quote made a paragraph", old: "> quoted", new: "quoted", want: outcomeEdited},
		edit{name: "a quote's marker", old: "> quoted", new: ">quoted", want: outcomeReady},
		edit{name: "a thematic break dropped", old: "\n---\n\n```sh", new: "\n```sh", want: outcomeEdited},
		edit{name: "a thematic break spelled otherwise", old: "\n---\n\n```sh", new: "\n* * *\n\n```sh", want: outcomeReady},
		edit{name: "the record added", old: "Chosen.\n", new: "Chosen.\n\n## Record\n\n```ratchet-record\n```\n", want: outcomeReady},
	)
}

func TestTheDecisionsSectionIsInNeitherHash(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/14")

	check(
		t,
		edit{name: "added to", old: "Chosen.\n", new: "Chosen.\n\n- [ ] And this.\n\n### More\n", want: outcomeReady},
		edit{name: "changed", old: "Chosen.", new: "Rejected.", want: outcomeReady},
		edit{name: "removed", old: "Chosen.\n", new: "", want: outcomeReady},
		edit{name: "the section removed", old: "## Decisions\n\nChosen.\n", new: "", want: outcomeReady},
		edit{name: "a section added after it", old: "Chosen.\n", new: "Chosen.\n\n## After\n", want: outcomeEdited},
	)
}

func TestPriorityAndGroupAreInNeitherHash(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/16")

	check(
		t,
		edit{name: "priority", old: "priority: P1", new: "priority: P3", want: outcomeReady},
		edit{name: "no priority", old: "priority: P1\n", new: "", want: outcomeReady},
		edit{name: "group", old: "group: billing", new: "group: search", want: outcomeReady},
		edit{name: "no group", old: "group: billing\n", new: "", want: outcomeReady},
	)
}

func TestAYAMLCommentIsInNeitherHash(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/17")

	check(
		t,
		edit{name: "in front matter", old: "# the suite", new: "# every test", want: outcomeReady},
		edit{name: "beside a dependency", old: " # First", new: "", want: outcomeReady},
		edit{name: "in a step block", old: "# What One needs.", new: "# Something else.", want: outcomeReady},
		edit{name: "added to a step block", old: "acks: [other]", new: "acks: [other] # why", want: outcomeReady},
	)
}

func TestRewrappingIsInNeitherHash(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-9/18")

	check(
		t,
		edit{name: "a paragraph joined", old: "[link](a.md \"T\"),\nan", new: "[link](a.md \"T\"), an", want: outcomeReady},
		edit{name: "a paragraph wrapped", old: "Some prose with", new: "Some\nprose\nwith", want: outcomeReady},
		edit{name: "a link wrapped", old: "an ![image](p.png \"P\")", new: "an ![image](p.png\n\"P\")", want: outcomeReady},
		edit{name: "a todo wrapped", old: "do the first thing", new: "do the first\n  thing", want: outcomeReady},
		edit{name: "a todo wrapped with no indentation", old: "do the first thing", new: "do the\nfirst thing", want: outcomeReady},
	)
}

// The mark of a todo under another is left out like any other's.
func TestTickingANestedTodoKeepsBothHashes(t *testing.T) {
	t.Parallel()

	doc := frontPrefix + "## Step\n\n- [ ] a\n  - [ ] b\n    1. [ ] c\n"
	for _, mark := range []string{"  - [x] b", "  - [-] b", "  - [/] b"} {
		if got, want := hashes(t, strings.Replace(doc, "  - [ ] b", mark, 1)), hashes(t, doc); got != want {
			t.Errorf("%q: %+v, want %+v", mark, got, want)
		}
	}
	if got, want := hashes(t, strings.Replace(doc, "1. [ ] c", "1. [x] c", 1)), hashes(t, doc); got != want {
		t.Errorf("c: %+v, want %+v", got, want)
	}
}

// A pipe in a code span splits a table's cell, and the text after the last
// column is shown by no viewer and is in the file all the same.
func TestTextBeyondATablesColumnsIsInTheTextHash(t *testing.T) {
	t.Parallel()

	doc := frontPrefix + "## Step\n\n- [ ] a\n\n| do | how |\n|---|---|\n| deploy | run `make build | tee log` on staging |\n"
	before, after := hashes(t, doc), hashes(t, strings.Replace(doc, "staging", "production", 1))
	if before.Text == after.Text || before.Contract != after.Contract {
		t.Errorf("%+v then %+v", before, after)
	}
	// An escaped pipe at the end of the last cell is text, not a cell's end.
	piped := doc + "| b | c\\| |\n"
	if hashes(t, piped).Text == hashes(t, strings.Replace(piped, `c\|`, `c\`, 1)).Text {
		t.Error("an escaped pipe at the end is not in the text hash")
	}
}

// A no-break space is no blank to the parser, so before a row's first pipe it
// is the row's first cell.
func TestTextAfterABlankThatIsACellIsInTheTextHash(t *testing.T) {
	t.Parallel()

	for _, blank := range []string{"\u00a0", "\u3000", "\u2003", "\v", "\f"} {
		doc := frontPrefix + "## Step\n\n- [ ] a\n\n| do |\n|---|\n" + blank + "|run on staging\n"
		if hashes(t, doc).Text == hashes(t, strings.Replace(doc, "staging", "production", 1)).Text {
			t.Errorf("%q: the text after it is not in the hash", blank)
		}
	}
}

// A block in the Decisions section is an example, above the first step too: it
// leaves every gate known, and a ready plan ready.
func TestABlockInADecisionsSectionAboveTheFirstStep(t *testing.T) {
	t.Parallel()

	doc := approve(t, planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "gates: [make]",
		closed: false,
	}}))
	with := strings.Replace(doc, "## One", "## Decisions\n\n```ratchet\ngates: [other]\n```\n\n## One", 1)
	got := set(with)[0]
	if got.Approval != status.ApprovalReady || len(got.Findings) != 0 {
		t.Fatalf("%s, %v", got.Approval, got.Findings)
	}
	if gate, err := got.Report.Steps[0].Gate(); err != nil || len(gate) != 1 || gate[0].Run != "make" {
		t.Errorf("%v, %v", gate, err)
	}
}

// A definition shows as nothing, so it changes nothing wherever in an item it
// is.
func TestAnUnusedDefinitionInAListItem(t *testing.T) {
	t.Parallel()

	doc := frontPrefix + "## Step\n\n- [ ] a\n\n- b\n\n  c\n"
	for _, with := range []string{
		strings.Replace(doc, "- b", "- [u]: x.md\n\n  b", 1),
		strings.Replace(doc, "  c", "  [u]: x.md\n\n  c", 1),
		strings.Replace(doc, "- b\n\n  c\n", "- b\n\n  c\n\n  [u]: x.md\n", 1),
	} {
		if got, want := hashes(t, with), hashes(t, doc); got != want {
			t.Errorf("%q: %+v, want %+v", with, got, want)
		}
	}
}
