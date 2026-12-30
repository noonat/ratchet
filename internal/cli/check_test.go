package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// checked runs ratchet check in dir with the files of root's "home" as the
// user's own, and a fake git in which each folder of repos is a repository.
func checked(t *testing.T, root, dir string, repos []string, args ...string) ran {
	t.Helper()
	var g git.Git
	if len(repos) > 0 {
		fake := gitfake.New(t)
		for _, repo := range repos {
			put(t, root+"/"+repo+"/.git/HEAD", "ref: refs/heads/main\n")
			fake.Init(root + "/" + repo)
		}
		g = fake
	}
	var stdout, stderr strings.Builder
	code := Run(Process{
		Args: append([]string{"check"}, args...), Stdout: &stdout, Stderr: &stderr, Dir: dir, Git: g,
		Env: []string{"HOME=" + root + "/home"},
	})
	return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// lineOf returns the number of the first line of content that holds part.
func lineOf(t *testing.T, content, part string) int {
	t.Helper()
	before, _, found := strings.Cut(content, part)
	if !found {
		t.Fatalf("no line holds %q", part)
	}
	return strings.Count(before, "\n") + 1
}

// wanted is a finding that a fixture has to give.
type wanted struct {
	path string
	// at is a part of the line that the finding is at, and "" for one about the
	// whole file.
	at string
	// holds are parts of its message.
	holds []string
}

// fixture is files that hold one kind of finding.
type fixture struct {
	files map[string]string
	repos []string
	// args are those after check, which defaults to none.
	args []string
	want []wanted
}

const workspaceOfPlans = `{"version": 1, "workspace": {"plans": ["plans"]}}`

// plain1 is a clean plan with one open step.
func plain1(digit string, lines ...string) string {
	return front(digit, lines...) + "# Plan " + digit + "\n\n" + steps(" ")
}

// fixtures holds one of each finding, by its code.
func fixtures(t *testing.T) map[api.FindingCode]fixture {
	t.Helper()
	plans := func(files map[string]string, want ...wanted) fixture {
		all := map[string]string{"ratchet.json": workspaceOfPlans}
		for name, content := range files {
			all["plans/"+name] = content
		}
		return fixture{files: all, want: want}
	}
	one := func(content, at string, holds ...string) fixture {
		return plans(map[string]string{"a.md": content}, wanted{path: "plans/a.md", at: at, holds: holds})
	}
	settings := func(files map[string]string, path, at string, holds ...string) fixture {
		return fixture{files: files, want: []wanted{{
			path:  path,
			at:    at,
			holds: holds,
		}}}
	}

	closedOpen := recorded(t, front("1")+"# A\n\n## Step 1\n\n- [x] a\n- [ ] added by hand\n\n", closed("Step 1"))
	unbacked := recorded(t, front("1")+"# A\n\n## Step 1\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] a\n\n",
		plan.Row{
			Event: plan.EventClose, Step: "Step 1", Relied: []plan.Relied{}, Trees: map[string]*string{},
			Acks: []string{"reviewed"},
		})

	return map[api.FindingCode]fixture{
		api.FindingCodeUnreadablePlan: one("---\nratchet: 1\nplan: p-11111111\nprioity: P1\n---\n", "prioity", "priority"),
		api.FindingCodeBadRow: one(front("1")+"# A\n\n## Record\n\n```ratchet-record\nnot a row\n```\n",
			"not a row", "the record row"),
		api.FindingCodeUnreadableBlock: one(front("1")+"# A\n\n## S\n\n```ratchet\nbogus: 1\n```\n\n- [ ] a\n",
			"bogus", "bogus"),
		api.FindingCodeBlockOutsideStep: one(front("1")+"# A\n\n```ratchet\nacks: [reviewed]\n```\n\n"+steps(" "),
			"```ratchet"),
		api.FindingCodeDuplicatePlanID: plans(
			map[string]string{"a.md": plain1("1"), "b.md": plain1("1")},
			wanted{path: "plans/a.md", holds: []string{"plans/b.md has the plan ID"}},
			wanted{path: "plans/b.md", holds: []string{"plans/a.md has the plan ID"}},
		),
		api.FindingCodeAfterLandingOrder: one(front("1")+"# A\n\n## First\n\n```ratchet\nafter_landing: true\n```\n\n"+
			"- [ ] a\n\n## Second\n\n- [ ] b\n", "## Second", "after_landing"),
		api.FindingCodeUnknownMark:         one(front("1")+"# A\n\n## S\n\n- [ ] a\n- [?] b\n", "- [?]"),
		api.FindingCodeCheckboxInDecisions: one(front("1")+"# A\n\n## Decisions\n\n- [ ] choose\n", "choose"),
		api.FindingCodeDecisionsRepeated: one(front("1")+"# A\n\n## Decisions\n\nOne.\n\n## Decisions\n\nTwo.\n",
			"## Decisions\n\nTwo", "second Decisions"),
		api.FindingCodeSkipMissing:      one(front("1")+"# A\n\n## S\n\n- [-] a\n", "- [-]", "no skip row"),
		api.FindingCodeOpenInClosedStep: one(closedOpen, "added by hand", "added by hand"),
		api.FindingCodeOpenInDoneFolder: plans(map[string]string{"done/a.md": plain1("1")},
			wanted{path: "plans/done/a.md", holds: []string{`"done"`}}),
		api.FindingCodeCloseUnbacked: one(unbacked, `"event":"close"`, `no ack row for "reviewed"`),
		api.FindingCodeDependencyUnknown: one(plain1("1", "depends_on: [p-99999999]"), "depends_on",
			"p-99999999"),
		api.FindingCodeDependencySelf: one(plain1("1", "depends_on: [p-11111111]"), "depends_on", "itself"),
		api.FindingCodeDependencyRepeated: plans(
			map[string]string{
				"a.md": front("1", "depends_on:", "  - p-22222222", "  - p-22222222 # again") + "# A\n\n" + steps(" "),
				"b.md": plain1("2"),
			},
			wanted{path: "plans/a.md", at: "# again", holds: []string{"too"}},
		),
		// The titles are in the order that depends_on leads through them.
		api.FindingCodeDependencyCycle: plans(
			map[string]string{
				"a.md": plain1("1", "depends_on: [p-33333333]"),
				"b.md": plain1("2", "depends_on: [p-11111111]"),
				"c.md": plain1("3", "depends_on: [p-22222222]"),
			},
			wanted{path: "plans/a.md", at: "depends_on", holds: []string{
				`"Plan 1" (p-11111111) depends on "Plan 3" (p-33333333) depends on "Plan 2" (p-22222222) depends on "Plan 1"`,
			}},
			wanted{path: "plans/b.md", at: "depends_on"},
			wanted{path: "plans/c.md", at: "depends_on"},
		),
		api.FindingCodeGroupNearMatch: plans(
			map[string]string{
				"a.md": plain1("1", "group: billing"),
				"b.md": plain1("2", "group: billing"),
				"c.md": plain1("3", "group: biling"),
			},
			wanted{path: "plans/c.md", at: "group:", holds: []string{`"billing"`}},
		),
		// Two bad mappings are both reported.
		api.FindingCodeBadSettings: {
			files: map[string]string{
				"ratchet.json": "{\"version\": 1, \"workspace\": {\n\"repos\": {\n\"one\": \"gone\",\n" +
					"\"two\": \"repo/sub\"\n}}}",
				"repo/sub/": "",
			},
			repos: []string{"repo"},
			want: []wanted{
				{
					path:  "ratchet.json",
					at:    `"one"`,
					holds: []string{`"workspace.repos.one"`, "is not there"},
				},
				{
					path:  "ratchet.json",
					at:    `"two"`,
					holds: []string{"subfolder of the git work tree"},
				},
			},
		},
		api.FindingCodeRepositoryMisplaced: settings(map[string]string{
			"ratchet.json": `{"version": 1, "workspace": {"repos": {"app": "app"}}, "repository": {"setup": ["true"]}}`,
			"app/":         "",
		}, "ratchet.json", "", "has no effect"),
		api.FindingCodeLogsNotIgnored: {
			files: map[string]string{
				"ratchet.json": "{\"version\": 1, \"workspace\": {\n\"logs\": \"app/logs\"}}",
				"app/":         "",
			},
			repos: []string{"app"},
			want: []wanted{{
				path:  "ratchet.json",
				at:    `"logs"`,
				holds: []string{"does not ignore"},
			}},
		},
		api.FindingCodeApprovalLoosened: settings(map[string]string{
			"ratchet.json":                      `{"version": 1, "workspace": {"approval": "none"}}`,
			"home/.config/ratchet/ratchet.json": `{"version": 1, "defaults": {"approval": "eyeball"}}`,
		}, "ratchet.json", "", "cannot turn off"),
	}
}

// documented returns the codes of the table of findings in the documents.
func documented(t *testing.T) []api.FindingCode {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "docs", "agent-contract.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(content), "The findings and their codes:\n\n")
	if !found {
		t.Fatal("no table of findings")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	cell := regexp.MustCompile("(?m)^\\|[^|]*\\| `([a-z-]+)` \\|")
	var codes []api.FindingCode
	for _, m := range cell.FindAllStringSubmatch(table, -1) {
		codes = append(codes, api.FindingCode(m[1]))
	}
	// The floor fails a table that was not read.
	if len(codes) < 20 {
		t.Fatalf("read %d codes", len(codes))
	}
	return codes
}

// A new row in the table without a fixture fails here.
func TestEveryDocumentedFindingFailsTheCheck(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "STA-15/1")

	all := fixtures(t)
	codes := documented(t)
	for code := range all {
		if !slices.Contains(codes, code) {
			t.Errorf("%s is not in the documents", code)
		}
	}
	for _, code := range codes {
		f, found := all[code]
		if !found {
			t.Errorf("%s has no fixture", code)
			continue
		}
		t.Run(string(code), func(t *testing.T) {
			t.Parallel()
			expect(t, code, f)
		})
	}
}

// expect runs the fixture and fails unless each finding it wants is reported, in
// text and in JSON.
func expect(t *testing.T, code api.FindingCode, f fixture) {
	t.Helper()
	root := tree(t, f.files)
	text := checked(t, root, root, f.repos, f.args...)
	got := checked(t, root, root, f.repos, append(f.args, "--json")...)
	if text.code != 1 || got.code != 1 || strings.Contains(text.stderr, "ratchet: ") {
		t.Errorf("exit %d and %d, standard error %q", text.code, got.code, text.stderr)
	}
	var document api.Findings
	decode(t, got.stdout, &document)
	for _, want := range f.want {
		at := 0
		if want.at != "" {
			at = lineOf(t, f.files[want.path], want.at)
		}
		i := slices.IndexFunc(document.Findings, func(d api.Finding) bool {
			return d.Code == code && d.Path == want.path && d.Line == at
		})
		if i < 0 {
			t.Errorf("no %s at %s:%d:\n%s", code, want.path, at, got.stdout)
			continue
		}
		for _, part := range want.holds {
			if !strings.Contains(document.Findings[i].Message, part) {
				t.Errorf("the message does not hold %q: %s", part, document.Findings[i].Message)
			}
		}
		prefix := want.path + ": " + string(code) + ": "
		if at > 0 {
			prefix = want.path + ":" + strconv.Itoa(at) + ": " + string(code) + ": "
		}
		if !strings.Contains("\n"+text.stdout, "\n"+prefix) {
			t.Errorf("no line begins %q:\n%s", prefix, text.stdout)
		}
	}
}

// reported runs the fixture of each code.
func reported(t *testing.T, codes ...api.FindingCode) {
	t.Helper()
	all := fixtures(t)
	for _, code := range codes {
		expect(t, code, all[code])
	}
}

func TestADependencyThatIsWrong(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-12/1")

	reported(t, api.FindingCodeDependencyCycle, api.FindingCodeDependencySelf, api.FindingCodeDependencyRepeated, api.FindingCodeDependencyUnknown)
}

func TestAGroupThatIsNearlyAnother(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-16/3")

	reported(t, api.FindingCodeGroupNearMatch)
}

func TestTheDecisionsSection(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-5/3")
	testutil.Covers(t, "FMT-5/4")

	reported(t, api.FindingCodeCheckboxInDecisions, api.FindingCodeDecisionsRepeated)
}

func TestAnOpenTodoInAClosedStep(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-4/2")

	reported(t, api.FindingCodeOpenInClosedStep)
}

func TestAnOpenPlanUnderDone(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-8/1")

	reported(t, api.FindingCodeOpenInDoneFolder)
}

func TestACloseWithAMissingAck(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-14/5")

	reported(t, api.FindingCodeCloseUnbacked)
}

func TestTwoBadMappings(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-7/3")

	reported(t, api.FindingCodeBadSettings)
}

func TestALogsFolderThatIsNotIgnored(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-7/6")

	reported(t, api.FindingCodeLogsNotIgnored)
}

func TestAStepOutOfAfterLandingOrder(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-9/8")

	reported(t, api.FindingCodeAfterLandingOrder)
}

// FMT-5/3 and STA-8/1 also say what a listing shows.
func TestWhatIsListedBesideAFinding(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-5/3")
	testutil.Covers(t, "STA-8/1")
	testutil.Covers(t, "FMT-9/8")

	root := tree(t, map[string]string{
		"a.md":      front("1") + "# A\n\n" + steps(" ") + "## Decisions\n\n- [ ] choose\n",
		"done/b.md": front("2") + "# B\n\n" + steps("x", " "),
		"c.md": front("3") + "# C\n\n## First\n\n```ratchet\nafter_landing: true\n```\n\n- [ ] a\n\n" +
			"## Second\n\n- [ ] b\n",
	})
	// The checkbox in Decisions makes no step and is in no count, the plan in
	// done/ reports its open steps, and the one out of order is read.
	holds(t, root, []string{
		"a.md  A  draft  0/1", "done/b.md  B  working  0/2", "c.md  C  draft  0/2",
	}, "list", "--dir", ".")

	// The finding refuses a ready mark.
	content, err := os.ReadFile(root + "/c.md")
	if err != nil {
		t.Fatal(err)
	}
	entries := status.Set([]status.File{{
		Path:    "c.md",
		Content: content,
	}})
	if !slices.ContainsFunc(entries[0].ReadyFindings(), func(f plan.Finding) bool {
		return f.Code == api.FindingCodeAfterLandingOrder
	}) {
		t.Errorf("got %+v", entries[0].ReadyFindings())
	}
}

func TestACleanScopePrintsNothing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-22/3")

	root := tree(t, map[string]string{"ratchet.json": workspaceOfPlans, "plans/a.md": plain1("1")})
	if got := checked(t, root, root, nil); got != (ran{}) {
		t.Errorf("got %+v", got)
	}
	got := checked(t, root, root, nil, "--json")
	if got != (ran{stdout: `{"findings":[]}` + "\n"}) {
		t.Errorf("got %+v", got)
	}
}

func TestACycleAndABadWorkspaceFile(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-22/1")

	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "plnas": []}}`,
		"plans/a.md":   plain1("1", "depends_on: [p-22222222]"),
		"plans/b.md":   plain1("2", "depends_on: [p-11111111]"),
	})
	got := checked(t, root, root, nil)
	if got.code != 1 || !strings.Contains(got.stdout, "dependency-cycle") ||
		!strings.Contains(got.stdout, "ratchet.json:1: bad-settings: ") || !strings.Contains(got.stdout, "plnas") {
		t.Errorf("got %+v", got)
	}
}

func TestThePathsGiven(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-22/2")
	testutil.Covers(t, "AGC-22/5")
	testutil.Covers(t, "AGC-22/6")

	root := tree(t, map[string]string{
		"ratchet.json":   workspaceOfPlans,
		"README.md":      "# Read me\n",
		"notes.txt":      "---\nratchet: 1\n---\n",
		"plans/014.md":   plain1("1"),
		"plans/015.md":   plain1("2", "depends_on: [p-11111111]"),
		"plans/a/b/c.md": plain1("3"),
	})
	got := checked(t, root, root, nil, "README.md", "deleted.md", "notes.txt", "plans/014.md")
	want := ran{stderr: "warning: deleted.md: this path names no file or folder\n"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	got = checked(t, root, root, nil, "missing.md")
	if got != (ran{stderr: "warning: missing.md: this path names no file or folder\n"}) {
		t.Errorf("got %+v", got)
	}
	// Every plan under a folder, and a dependency read from the scope.
	put(t, root+"/plans/a/b/d.md", front("4", "prioity: P1")+"# D\n")
	got = checked(t, root, root, nil, "plans/")
	if got.code != 1 || got.stderr != "" || !strings.HasPrefix(got.stdout, "plans/a/b/d.md:4: unreadable-plan: ") {
		t.Errorf("got %+v", got)
	}
	// A problem in a plan that was not named is not reported.
	if got = checked(t, root, root, nil, "plans/015.md"); got != (ran{}) {
		t.Errorf("got %+v", got)
	}
	// One named twice, and by a link, is read once.
	link(t, root+"/plans/014.md", root+"/again.md")
	if got = checked(t, root, root, nil, "plans/014.md", "plans/../plans/014.md", "again.md"); got != (ran{}) {
		t.Errorf("got %+v", got)
	}
}

func TestAFrontMatterThatDoesNotParse(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-22/4")

	root := tree(t, map[string]string{
		"plans/a.md": "---\nratchet: 1\n\tbad: [\n---\n",
		"plans/b.md": "---\nratchett: 1\n---\n",
	})
	for _, path := range []string{"plans/a.md", "plans/b.md", "plans"} {
		got := checked(t, root, root, nil, path)
		if got.code != 1 || !strings.Contains(got.stdout, ": unreadable-plan: ") {
			t.Errorf("check %s: %+v", path, got)
		}
	}
}

func TestPathsWithNoScope(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a.md": plain1("1", "depends_on: [p-99999999, p-11111111]", "group: biling"),
		"b.md": plain1("1", "group: billing"),
		"c.md": plain1("2", "group: billing"),
	})
	got := checked(t, root, root, nil, "a.md", "b.md", "c.md")
	// What needs no other plan is still checked, and two files that were given
	// show by themselves that they have one ID.
	if got.code != 1 || strings.Count(got.stdout, "\n") != 3 || !strings.Contains(got.stdout, "dependency-self") ||
		strings.Count(got.stdout, ": duplicate-plan-id: ") != 2 {
		t.Errorf("got %+v", got)
	}
	for _, code := range []string{
		"dependency-unknown", "dependency-cycle", "duplicate-plan-id beyond the files given", "group-near-match",
	} {
		skipped := "warning: skipped the check for " + code + ", which needs the other plans: give --plan <file> or --dir <folder>"
		if strings.Count(got.stderr, skipped) != 1 {
			t.Errorf("standard error does not say once that %s is skipped:\n%s", code, got.stderr)
		}
	}
	// With no path there is nothing to check.
	got = checked(t, root, root, nil)
	if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "there is no scope") {
		t.Errorf("got %+v", got)
	}
}

// A workspace that lists no plans still has its own file to check.
func TestAWorkspaceWithNoPlans(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"ratchet.json": `{"version": 1, "workspace": {"repos": {"a": "gone"}}}`})
	got := checked(t, root, root, nil)
	if got.code != 1 || !strings.HasPrefix(got.stdout, "ratchet.json:1: bad-settings: ") ||
		!strings.HasPrefix(got.stderr, "warning: no plan was checked: ") {
		t.Errorf("got %+v", got)
	}
}

// The files that the scope uses are the workspace's, each mapped repository's
// and the user's.
func TestEachSettingsFileOfTheScope(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/3")

	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans", "gone"], "repos": {"app": "app"}},
 "repository": {"setup": ["true"]}}`,
		"app/ratchet.json":                  "{\"version\": 1, \"repository\": {\n\"timout\": \"1m\"}}",
		"home/.config/ratchet/ratchet.json": "{\"version\": 1,\n\"workspace\": {}}",
		"plans/":                            "",
	})
	got := checked(t, root, root, nil)
	for _, prefix := range []string{
		"app/ratchet.json:2: bad-settings: ",
		"home/.config/ratchet/ratchet.json:2: bad-settings: ",
		"ratchet.json: repository-misplaced: ",
		`ratchet.json:1: bad-settings: "workspace.plans" lists gone: there is no folder at `,
	} {
		if !strings.Contains("\n"+got.stdout, "\n"+prefix) {
			t.Errorf("no line begins %q:\n%+v", prefix, got)
		}
	}
	if got.code != 1 || strings.Count(got.stdout, "\n") != 4 {
		t.Errorf("got %+v", got)
	}
	// The object changes nothing else.
	put(t, root+"/plans/a.md", plain1("1"))
	put(t, root+"/ratchet.json", `{"version": 1, "workspace": {"plans": ["plans"]}, "repository": {"setup": ["true"]}}`)
	holds(t, root, []string{"a.md  Plan 1"}, "list")
}

// A file named by its path is checked as settings, wherever the command runs.
func TestASettingsFileNamed(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json":     `{"version": 1, "workspace": {"repos": {"app": "../app"}}}`,
		"app/ratchet.json":   `{"version": 1, "repository": {}}`,
		"other/ratchet.json": `{"version": 1, "repository": {}}`,
		"bad/ratchet.json":   `{"version": 2}`,
	})
	if got := checked(t, root, root+"/w", nil, "../app/ratchet.json"); got.code != 0 || got.stdout != "" {
		t.Errorf("a repository that is mapped: %+v", got)
	}
	got := checked(t, root, root+"/w", nil, "../other/ratchet.json", "../bad/ratchet.json")
	// A path above the working directory is written from the root.
	want := root + "/bad/ratchet.json:1: bad-settings: "
	if got.code != 1 || !strings.HasPrefix(got.stdout, want) ||
		!strings.Contains(got.stdout, root+"/other/ratchet.json: repository-misplaced: ") {
		t.Errorf("got %+v", got)
	}
	// With no workspace nothing says where the repositories are.
	if got = checked(t, root, root, nil, "other/ratchet.json"); got.code != 0 || got.stdout != "" {
		t.Errorf("got %+v", got)
	}
}

func TestALogsFolderThatNeedsNoFinding(t *testing.T) {
	t.Parallel()

	for _, logs := range []string{"app/ignored/logs", "logs", "app/.git/logs"} {
		root := tree(t, map[string]string{
			"ratchet.json": `{"version": 1, "workspace": {"logs": "` + logs + `"}}`,
			"app/":         "",
		})
		put(t, root+"/app/.git/HEAD", "")
		fake := gitfake.New(t)
		fake.Init(root + "/app")
		fake.Ignore(root+"/app", "ignored/")
		var stdout, stderr strings.Builder
		code := Run(Process{Args: []string{"check"}, Stdout: &stdout, Stderr: &stderr, Dir: root, Git: fake})
		if code != 0 || stdout.Len() > 0 {
			t.Errorf("logs %s: %d %q %q", logs, code, stdout.String(), stderr.String())
		}
	}
}

// A check that cannot ask git cannot say that the folder is ignored.
func TestAGitThatCannotBeFound(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":  `{"version": 1, "workspace": {"logs": "app/logs"}}`,
		"app/.git/HEAD": "",
	})
	var stdout, stderr strings.Builder
	p := Process{
		Args: []string{"check"}, Stdout: &stdout, Stderr: &stderr, Dir: root, TempDir: root,
		Env: []string{"PATH=" + root},
	}
	if code := Run(p); code != 1 || stdout.Len() > 0 || !strings.Contains(stderr.String(), "git") {
		t.Errorf("= %d %q %q", code, stdout.String(), stderr.String())
	}
}

func TestAResolvedMergePasses(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-10/1")
	testutil.Covers(t, "CON-10/2")

	body := front("1") + "# A\n\n" + steps("x", "x")
	mine := recorded(t, body, closed("Step 1"))
	theirs := recorded(t, body, closed("Step 2"))
	row := func(content string) string {
		_, after, _ := strings.Cut(content, "```ratchet-record\n")
		return strings.TrimSuffix(after, "```\n")
	}
	record := body + "## Record\n\n```ratchet-record\n"
	conflicted := record + "<<<<<<< HEAD\n" + row(mine) + "=======\n" + row(theirs) + ">>>>>>> other\n```\n"
	root := tree(t, map[string]string{"a.md": conflicted})

	got := checked(t, root, root, nil, "a.md")
	want := "a.md:" + strconv.Itoa(lineOf(t, conflicted, "<<<<<<<")) + ": unreadable-plan: a merge conflict marker in the record: " +
		"keep both sides' rows, the current side's first, delete the marker lines"
	if got.code != 1 || !strings.HasPrefix(got.stdout, want) || strings.Count(got.stdout, "\n") != 1 {
		t.Errorf("got %+v, want %q", got, want)
	}
	put(t, root+"/a.md", record+row(mine)+row(theirs)+"```\n")
	if got = checked(t, root, root, nil, "a.md"); got.code != 0 || got.stdout != "" {
		t.Errorf("the resolved record: %+v", got)
	}
}

func TestOneBadPlanFailsTheCheckAndNotTheListing(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-13/3")

	root := tree(t, map[string]string{"a.md": badRecord(t, "1"), "b.md": plain1("2")})
	holds(t, root, []string{"  a.md  cannot be read: ", "b.md  Plan 2"}, "list", "--dir", ".")
	if got := checked(t, root, root, nil, "--dir", "."); got.code != 1 || !strings.HasPrefix(got.stdout, "a.md:") {
		t.Errorf("got %+v", got)
	}
}

// A line that would be a todo right below an HTML tag is read as HTML, and one
// inside a comment was left out on purpose.
func TestATodoThatHTMLSwallows(t *testing.T) {
	t.Parallel()

	content := front("1") + "# A\n\n## S\n\n- [ ] a\n\n<details>\n- [ ] swallowed\n</details>\n\n<!--\n- [ ] left out\n-->\n"
	root := tree(t, map[string]string{"a.md": content})
	got := checked(t, root, root, nil, "a.md")
	want := "a.md:" + strconv.Itoa(lineOf(t, content, "swallowed")) + ": unknown-mark: "
	if got.code != 1 || !strings.HasPrefix(got.stdout, want) || strings.Count(got.stdout, "\n") != 1 {
		t.Errorf("got %+v, want %q", got, want)
	}
}

// The command that a refusal prints for a name with a control character names
// the file when a shell reads it.
func TestTheFixForAHostileName(t *testing.T) {
	t.Parallel()

	const name = "evil\x1b[31m.md"
	root := tree(t, map[string]string{name: badRecord(t, "1"), "-x.md": badRecord(t, "2")})
	got := command(root, "list", name, "--dir", ".")
	if want := `fix: ratchet check $'evil\x1b[31m.md' --dir .` + "\n"; !strings.HasSuffix(got.stderr, want) {
		t.Errorf("got %q, want %q", got.stderr, want)
	}
	got = command(root, "list", "--dir", ".", "--", "-x.md")
	// A name that starts with - is given from the root, so no flag is read.
	if want := "fix: ratchet check " + root + "/-x.md --dir .\n"; !strings.HasSuffix(got.stderr, want) {
		t.Errorf("got %q, want %q", got.stderr, want)
	}
	// The command that was printed finds the file, whose name is one line.
	got = checked(t, root, root, nil, name)
	if got.code != 1 || !strings.HasPrefix(got.stdout, `evil\x1b[31m.md:`) {
		t.Errorf("got %+v", got)
	}
}

// quiet fails unless the check of root finds nothing and says nothing.
func quiet(t *testing.T, root, dir string, args ...string) {
	t.Helper()
	if got := checked(t, root, dir, nil, args...); got != (ran{}) {
		t.Errorf("check %q: %+v", args, got)
	}
}

func TestAPlanThatIsNotOpenOrNotUnderDone(t *testing.T) {
	t.Parallel()

	finished := recorded(t, front("1")+"# A\n\n"+steps("x"), closed("Step 1"))
	parked := recorded(t, front("2")+"# B\n\n"+steps(" "), plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "later"})
	root := tree(t, map[string]string{"done/a.md": finished, "done/b.md": parked, "c.md": badRecord(t, "3")})
	if got := checked(t, root, root, nil, "done"); got.code != 0 || got.stdout != "" {
		t.Errorf("got %+v", got)
	}

	for _, folder := range []string{"finished", "done"} {
		put(t, root+"/x/"+folder+"/d.md", plain1("4"))
		got := checked(t, root, root, nil, "--dir", "x/"+folder)
		want := "x/" + folder + `/d.md: open-in-done-folder: the plan is open and is in the folder "` + folder + `"`
		if got.code != 1 || !strings.HasPrefix(got.stdout, want) {
			t.Errorf("got %+v, want %q", got, want)
		}
		if err := os.RemoveAll(root + "/x"); err != nil {
			t.Fatal(err)
		}
	}
}

// The plans read for a dependency of --plan are not checked.
func TestCheckOfOnePlan(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a.md": plain1("1", "depends_on: [p-22222222]"),
		"b.md": plain1("2", "depends_on: [p-22222222]"),
	})
	quiet(t, root, root, "--plan", "a.md")
}

func TestASettingsProblemIsReportedOnce(t *testing.T) {
	t.Parallel()

	// One file is the workspace's and its repository's.
	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["."], "repos": {"app": "."}}, "nope": 1}`,
	})
	got := checked(t, root, root, []string{"."})
	if got.code != 1 || strings.Count(got.stdout, "\n") != 1 {
		t.Errorf("got %+v", got)
	}
}

// An outer file that names no workspace is passed over, and its problems are
// still reported. One that is a workspace's stops every other command at it.
func TestABrokenFileAboveTheWorkspace(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":      `{"version": 1, "workspacee": {}}`,
		"app/ratchet.json":  `{"version": 1, "workspace": {"plans": ["plans"]}}`,
		"app/.git/HEAD":     "",
		"app/plans/a.md":    plain1("1"),
		"app/plans/done/":   "",
		"locked/.git/HEAD":  "",
		"locked/in/.gitkee": "",
	})
	got := checked(t, root, root+"/app", nil)
	if got.code != 1 || !strings.HasPrefix(got.stdout, root+"/ratchet.json:1: bad-settings: ") ||
		strings.Count(got.stdout, "\n") != 1 {
		t.Errorf("got %+v", got)
	}
	// With paths, the file that stops a scope is named once on standard error.
	got = checked(t, root, root+"/app", nil, "plans/a.md")
	want := "warning: " + root + "/ratchet.json has problems; run ratchet check " + root + "/ratchet.json\n"
	if got != (ran{stderr: want}) {
		t.Errorf("got %+v, want %q", got, want)
	}

	// Every other command stops at the first file with a problem, and reads no
	// further one.
	put(t, root+"/locked/ratchet.json", `{"version": 1, "nope": 1}`)
	if err := os.Mkdir(root+"/locked/in/ratchet.json", 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, root+"/ratchet.json", `{"version": 1}`)
	if err := os.WriteFile(root+"/locked/in/.git", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fails(t, root+"/locked/in", 1, []string{"locked/ratchet.json:1: "}, "list")
}

func TestWhatIsNeitherPlanNorSettings(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"sub/": ""})
	for _, name := range []string{"pipe.txt", "sub/pipe.json"} {
		if err := syscall.Mkfifo(root+"/"+name, 0o600); err != nil {
			t.Fatal(err)
		}
		quiet(t, root, root, name)
	}
	fails(t, root, 2, []string{"a path is empty"}, "check", "")
}

func TestASettingsFileWithItsOwnWorkspace(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["locked/in"]}, "repository": {}}`,
		"w/locked/":      "",
	})
	if err := os.Chmod(root+"/w/locked", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root+"/w/locked", 0o755) })
	got := checked(t, root, root, nil, "w/ratchet.json")
	for _, part := range []string{
		"w/ratchet.json: repository-misplaced: ",
		`w/ratchet.json:1: bad-settings: "workspace.plans" lists locked/in: `,
		"permission denied",
	} {
		if !strings.Contains(got.stdout, part) {
			t.Errorf("the output does not hold %q: %+v", part, got)
		}
	}
	// No plan was checked, so no check was skipped.
	if got.code != 1 || got.stderr != "" {
		t.Errorf("got %+v", got)
	}
}

func TestAnApprovalThatLoosensNothing(t *testing.T) {
	t.Parallel()

	const user = "home/.config/ratchet/ratchet.json"
	for workspace, defaults := range map[string]string{
		`"eyeball"`: `{"version": 1, "defaults": {"approval": "eyeball"}}`,
		`"none"`:    `{"version": 1, "defaults": {"approval": "none"}}`,
		`"none" `:   `{"version": 1}`,
	} {
		root := tree(t, map[string]string{
			"ratchet.json": `{"version": 1, "workspace": {"plans": ["."], "approval": ` + workspace + `}}`,
			user:           defaults,
		})
		quiet(t, root, root)
	}
}

func TestTheLogsFolderOfARepository(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		logs    string
		ignored string
		holds   string
	}{
		// A pattern for a folder matches one that is not there yet.
		{
			logs:    "app/logs",
			ignored: "logs/",
		},
		{
			logs:    "app",
			ignored: "logs/",
			holds:   "is the root of the repository",
		},
	} {
		root := tree(t, map[string]string{
			"ratchet.json":  `{"version": 1, "workspace": {"plans": ["."], "logs": "` + tt.logs + `"}}`,
			"app/.git/HEAD": "",
		})
		fake := gitfake.New(t)
		fake.Init(root + "/app")
		fake.Ignore(root+"/app", tt.ignored)
		var stdout, stderr strings.Builder
		code := Run(Process{Args: []string{"check"}, Stdout: &stdout, Stderr: &stderr, Dir: root, Git: fake})
		if tt.holds == "" && code != 0 || tt.holds != "" && !strings.Contains(stdout.String(), tt.holds) {
			t.Errorf("logs %s: %d %q %q", tt.logs, code, stdout.String(), stderr.String())
		}
	}
}
