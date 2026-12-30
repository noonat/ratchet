package cli

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestAMistakeInTheCommandLine(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a.md": front("1") + "# A\n\n" + steps(" ")})
	for want, args := range map[string][]string{
		`unknown command "lst"`:                                 {"lst"},
		`unknown flag "--bogus"`:                                {"list", "--bogus"},
		`unknown flag "-x"`:                                     {"list", "-x"},
		`unknown flag "-json"`:                                  {"list", "-json"},
		`the flag "--json" comes before the command`:            {"--json", "list"},
		`the flag "--dir" comes before the command`:             {"--dir", ".", "list"},
		`log needs a plan`:                                      {"log", "--dir", "."},
		`unexpected argument "b"`:                               {"list", "a", "b"},
		`--dir needs a value`:                                   {"list", "--dir"},
		`--dir is empty; give it a value or leave it out`:       {"list", "--dir", ""},
		`--plan is empty; give it a value or leave it out`:      {"list", "--plan="},
		`--workspace is empty; give it a value or leave it out`: {"list", "--workspace", ""},
		`--group is empty; give it a value or leave it out`:     {"list", "--group", ""},
		`--message is empty; give it a value or leave it out`:   {"list", "-m", ""},
		`--by is "me"; give user or agent`:                      {"list", "--by", "me"},
		`--json takes no value`:                                 {"list", "--json=false"},
		`unknown flag "--all"`:                                  {"log", "a", "--all"},
	} {
		got := command(root, args...)
		var message string
		if got.code == 2 {
			message = got.stderr + got.stdout
		}
		if !strings.Contains(message, strings.ReplaceAll(want, `"`, `"`)) && !strings.Contains(message, strings.ReplaceAll(want, `"`, `\"`)) {
			t.Errorf("ratchet %q = %d\n%s%s\nwant 2 and %q", args, got.code, got.stdout, got.stderr, want)
		}
		if !strings.Contains(message, "ratchet --help") {
			t.Errorf("ratchet %q does not name --help:\n%s", args, message)
		}
	}
}

func TestGlobalFlagsAreTakenAfterTheCommandWord(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"-x.md": front("1") + "# X\n\n" + steps(" ")})
	holds(t, root, []string{`"open":1`}, "list", "--json", "--by", "agent", "--via=boss", "-m", "note", "--dir", ".")
	// The value of a flag is not read as a flag, and after -- neither is a plan.
	holds(t, root, []string{"X\n"}, "list", "--dir", ".", "-m", "--json", "--", "-x.md")
	holds(t, root, []string{"X\n"}, "list", "--message=--json", "--dir=.", "p-11111111")
}

func TestHelp(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"--help"}, {"list", "--help"}, {"log", "--help"}} {
		got := holds(t, t.TempDir(), []string{"usage: ratchet "}, args...)
		for _, part := range []string{"--plan <file>", "--dir <folder>", "--workspace <file>", "--json"} {
			if !strings.Contains(got, part) {
				t.Errorf("ratchet %q does not list %s:\n%s", args, part, got)
			}
		}
	}
	holds(t, t.TempDir(), []string{"ratchet list [<plan>]", "ratchet log <plan>", "--all", "--group <name>", "--priority <level>"}, "--help")
}

// The criteria that scope proves, checked once for what the command prints and
// returns.
func TestWhatTheCommandPrintsForAScope(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-1/1")
	testutil.Covers(t, "DIS-1/2")
	testutil.Covers(t, "DIS-1/3")
	testutil.Covers(t, "DIS-2/1")
	testutil.Covers(t, "DIS-2/2")
	testutil.Covers(t, "DIS-2/3")
	testutil.Covers(t, "DIS-2/4")
	testutil.Covers(t, "DIS-3/1")
	testutil.Covers(t, "DIS-3/2")
	testutil.Covers(t, "DIS-3/3")
	testutil.Covers(t, "DIS-3/4")

	empty := tree(t, nil)
	fails(t, empty, 1, []string{"--plan", "--dir", "ratchet.json", "fix: ratchet workspace init\n"}, "list")

	plan := func(digit, title string) string { return front(digit) + "# " + title + "\n\n" + steps(" ") }
	root := tree(t, map[string]string{
		"w/ratchet.json":           `{"version": 1, "workspace": {"plans": ["plans"]}}`,
		"w/plans/014-export.md":    plan("1", "Export"),
		"w/plans/a/notes.md":       plan("2", "A notes"),
		"w/plans/b/c/notes.md":     plan("3", "B notes"),
		"w/plans/export.md":        plan("4", "Exact"),
		"w/plans/export-v2.md":     plan("5", "Second"),
		"w/plans/.cache/hidden.md": plan("6", "Hidden"),
		"other/o.md":               plan("7", "Other"),
	})
	dir := root + "/w"
	got := holds(t, dir, []string{"5 open\n", "014-export.md", "a/notes.md", "b/c/notes.md"}, "list")
	if strings.Contains(got, "Hidden") || strings.Contains(got, "Other") {
		t.Errorf("got:\n%s", got)
	}
	prints(t, dir, "1 open\n\nin progress: none\n\n  --  o.md  Other  draft  0/1\n", "list", "--dir", "../other")
	fails(t, dir, 1, []string{"--plan ../other: ", "--dir"}, "list", "--plan", "../other")
	fails(t, dir, 1, []string{"--dir ./missing: there is no folder"}, "list", "--dir", "./missing")

	holds(t, dir, []string{"Export\np-11111111  014-export.md\n"}, "list", "014")
	holds(t, dir, []string{"B notes\n"}, "list", "p-33333333")
	holds(t, dir, []string{"Exact\n"}, "list", "export")
	holds(t, dir, []string{"A notes\n"}, "list", "a/notes")
	fails(t, dir, 1, []string{
		`"notes" names 2 plans`, "  p-22222222  A notes  a/notes.md\n",
		"  p-33333333  B notes  b/c/notes.md\n", "fix: ratchet list\n",
	}, "list", "notes")
	fails(t, dir, 1, []string{`no plan in the scope is named "port"; these have it in their path: 014-export.md`}, "list", "port")

	link(t, "plans", root+"/w/alias")
	link(t, "..", root+"/w/plans/loop")
	holds(t, dir, []string{"5 open\n"}, "list", "--dir", "alias")
}

func TestWhatTheCommandPrintsForAFileThatMayBeAPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-1/2")
	testutil.Covers(t, "FMT-1/3")
	testutil.Covers(t, "FMT-1/4")
	testutil.Covers(t, "FMT-1/5")
	testutil.Covers(t, "FMT-1/8")

	root := tree(t, map[string]string{
		"plain.md":  "## Step\n\n- [ ] x\n",
		"titled.md": "---\ntitle: notes\n---\n",
		"dated.md":  "---\ndate: 2026-01-01\nlang: en\n---\n",
		"bare.md":   "---\nplan: p-1234abcd\n---\n",
		"typo.md":   "---\nratchett: 1\n---\n",
		"yaml.md":   "---\nratchet: 1\nplan: [\n---\n",
	})
	got := holds(t, root, []string{
		"3 open\n", "bare.md  cannot be read: line 1: ", "typo.md  cannot be read: line 1: ", `line 2: front matter has an unknown key "ratchett"; did you mean "ratchet"?`, "yaml.md  cannot be read: line ",
	}, "list", "--dir", ".")
	for _, absent := range []string{"plain.md", "titled.md", "dated.md"} {
		if strings.Contains(got, absent) {
			t.Errorf("%s is listed:\n%s", absent, got)
		}
	}
	fails(t, root, 1, []string{
		`plain.md is not a plan: its front matter has no "ratchet" key`,
		"fix: ratchet plan init plain.md --dir .\n",
	}, "list", "plain.md", "--dir", ".")
}

func TestWhatTheCommandPrintsForADependencyName(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-8/1")
	testutil.Covers(t, "ORD-8/2")
	testutil.Covers(t, "ENG-5/2")

	root := tree(t, map[string]string{
		"old/081-moved.md": front("1") + "# Export\n\n" + steps(" "),
		"a.md":             front("2", "depends_on: [081]") + "# A\n\n" + steps(" "),
		"b.md":             front("3", "depends_on: [p-11111111]") + "# B\n\n" + steps(" "),
	})
	holds(t, root, []string{`; "081" names "Export", whose plan ID is p-11111111`, "  --  b.md  B  draft  0/1  waiting on Export (0/1)\n"},
		"list", "--dir", ".")
}

func TestWhatTheCommandPrintsForSettings(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/1")
	testutil.Covers(t, "DIS-4/2")
	testutil.Covers(t, "DIS-4/4")
	testutil.Covers(t, "DIS-4/5")
	testutil.Covers(t, "DIS-4/6")
	testutil.Covers(t, "DIS-4/9")
	testutil.Covers(t, "DIS-5/1")
	testutil.Covers(t, "DIS-5/2")
	testutil.Covers(t, "DIS-5/3")
	testutil.Covers(t, "DIS-5/4")
	testutil.Covers(t, "DIS-5/5")
	testutil.Covers(t, "DIS-6/3")
	testutil.Covers(t, "GATE-15/3")

	for content, message := range map[string]string{
		`{"version": 1, "workspace": {"repo": {}}}`:         `the nearest known key is "repos"`,
		`{"version": 1, "setup": ["npm ci"]}`:               `it belongs in "repository"`,
		`{"version": 2}`:                                    `"version" is 2, and the newest that this Ratchet supports is 1`,
		`{"version": 1, "workspace": {}, "defaults": {}}`:   "defaults",
		`{"version": 1, "repository": {"setup": "npm ci"}}`: `"repository.setup"`,
	} {
		root := tree(t, map[string]string{"ratchet.json": content})
		fails(t, root, 1, []string{"ratchet.json:1: ", message, "fix: ratchet check " + root + "/ratchet.json\n"}, "list", "--dir", ".")
	}

	body := front("1", "repos: [api]") + "# A\n\n## Step\n\n```ratchet\ngates: [{run: make, dir: ../web}]\n```\n\n- [x] Do\n\n"
	root := tree(t, map[string]string{
		"w/ratchet.json":     `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"api": "api"}}, "repository": {"setup": ["make"]}}`,
		"w/plans/a.md":       body,
		"w/api/ratchet.json": `{"version": 1, "workspace": {"plans": ["."]}}`,
		"w/api/.git/HEAD":    "",
		"w/api/internal/":    "",
		"w/web/.git/HEAD":    "",
		"w/api-2/.git":       "gitdir: ../api/.git/worktrees/api-2\n",
	})
	// The outer workspace file is used from each of these.
	for _, dir := range []string{"w", "w/api", "w/api/internal", "w/api-2"} {
		holds(t, root+"/"+dir, []string{`"workspace":"` + root + `/w/ratchet.json"`}, "list", "--json")
	}
	holds(t, root+"/w/api", []string{`"workspace":"` + root + `/w/api/ratchet.json"`},
		"list", "--json", "--workspace", "ratchet.json")
	// It is not found from a repository two levels below it.
	home := tree(t, map[string]string{"ratchet.json": `{"version": 1, "workspace": {"plans": ["."]}}`, "a/repo/.git/HEAD": ""})
	fails(t, home+"/a/repo", 1, []string{"there is no scope"}, "list")
	holds(t, root+"/w", []string{`gate unknown: line 12: "dir" has to be a folder inside the repository, not "../web"`}, "list", "a")
}
