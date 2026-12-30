package cli

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
)

func hintLine(t *testing.T, got ran) string {
	t.Helper()
	succeeded(t, got)
	_, hint, ok := strings.Cut(got.stdout, "\nnext: ")
	if !ok || strings.Count(hint, "\n") != 1 {
		t.Fatalf("missing final hint: %s", got.stdout)
	}
	return strings.TrimSuffix(hint, "\n")
}

func TestHintsFollowThePlanState(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-6/2")
	testutil.Covers(t, "AGC-6/5")
	testutil.Covers(t, "AGC-6/6")
	testutil.Covers(t, "AGC-6/7")
	body := front("1") + "# Plan\n\n## First\n\n- [/] One\n- [ ] Two\n- [ ] Three\n\n## Second\n\n- [ ] Four\n- [ ] Five\n"
	root := tree(t, map[string]string{"a.md": body})
	step, first := stepID(t, body, "First"), todoID(t, body, "One")
	second, third := todoID(t, body, "Two"), todoID(t, body, "Three")
	overview := hintLine(t, command(root, "list", "--plan", "a.md"))
	if overview != "finish the todos in progress with ratchet done or open them again with ratchet reset" {
		t.Fatal(overview)
	}
	hint := hintLine(t, command(root, "done", first, "--plan", "a.md"))
	if !strings.HasPrefix(hint, "ratchet start "+second+" --plan a.md") {
		t.Fatal(hint)
	}
	overview = hintLine(t, command(root, "list", "--plan", "a.md"))
	if overview != "ratchet list <plan> --plan a.md for a plan's detail" {
		t.Fatal(overview)
	}
	json := command(root, "list", "a.md", "--plan", "a.md", "--json")
	var detail api.Detail
	decode(t, json.stdout, &detail)
	if detail.Steps[0].Todos[0].State != "done" || strings.Contains(json.stdout, "next:") {
		t.Fatalf("%+v", json)
	}
	put(t, root+"/a.md", strings.ReplaceAll(body, "[/]", "[ ]"))
	hint = hintLine(t, command(root, "skip", todoID(t, body, "Four"), "--plan", "a.md", "-m", "later"))
	if !strings.HasPrefix(hint, "ratchet start "+step+" --plan a.md") {
		t.Fatal(hint)
	}
	var hints []string
	for _, single := range []bool{true, false} {
		put(t, root+"/a.md", strings.Replace(strings.Replace(body, "[ ] Two", "[/] Two", 1), "[ ] Three", "[/] Three", 1))
		groups := [][]string{{first, second, third}}
		if single {
			groups = [][]string{{first}, {second}, {third}}
		}
		for _, ids := range groups {
			hint = hintLine(t, command(root, append(append([]string{"done"}, ids...), "--plan", "a.md")...))
		}
		hints = append(hints, hint)
	}
	if hints[0] != hints[1] || !strings.HasPrefix(hints[0], "ratchet done "+step) {
		t.Fatal(hints)
	}
}

func TestWaitingHintNamesTheDependency(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-6/8")
	root := tree(t, map[string]string{
		"a.md": front("1", "depends_on: [p-22222222]") + "# A\n\n" + steps(" "),
		"b.md": front("2") + "# Library\n\n" + steps(" "),
	})
	hint := hintLine(t, command(root, "list", "a.md", "--dir", "."))
	if !strings.Contains(hint, "Library") || !strings.Contains(hint, "p-22222222") || strings.Contains(hint, "ratchet start") {
		t.Fatal(hint)
	}
}

// printedArgs has bash parse the command exactly as printed. The function
// records the arguments so the same test process can run the real command.
func printedArgs(t *testing.T, text string) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", "-c", "ratchet() { printf '%s\\0' \"$@\"; }; "+text)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("printed command %q: %v", text, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

func TestReasonRequiredFixPreservesTheCaller(t *testing.T) {
	t.Parallel()
	body := front("1") + "# Plan\n\n" + steps(" ")
	root := tree(t, map[string]string{"a.md": body})
	for _, args := range [][]string{{"skip", todoID(t, body, "Todo 1")}, {"plan", "append", "park", "a.md"}} {
		got := command(root, append(args, "--plan", "a.md", "--by", "user", "--via", "boss tool", "--json")...)
		refusal := refusalOf(t, got, api.CodeReasonRequired)
		if len(refusal.Fix) != 1 {
			t.Fatalf("%+v", refusal)
		}
		fix := strings.ReplaceAll(refusal.Fix[0], "<reason>", "'the reason'")
		succeeded(t, command(root, printedArgs(t, fix)...))
		rows := written(t, root+"/a.md")
		row := rows[len(rows)-1]
		if string(row.By) != "user" || row.Via != "boss tool" || row.Reason != "the reason" {
			t.Fatalf("fix recorded %+v", row)
		}
	}
}

func TestSessionChecksOlderAndInvalidWork(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-1/6")
	testutil.Covers(t, "FMT-7/6")
	body := front("1") + "# Plan\n\n" + steps(" ")
	newer := strings.Replace(body, "ratchet: 1", "ratchet: 2", 1)
	root := tree(t, map[string]string{"a.md": newer})
	holds(t, root, []string{"the plan is format version 2, and this ratchet reads version 1\n"}, "list", "--plan", "a.md")
	if got := command(root, "start", todoID(t, body, "Todo 1"), "--plan", "a.md"); got.code != 1 || readFile(t, root+"/a.md") != newer {
		t.Fatalf("%+v", got)
	}
	put(t, root+"/a.md", strings.Replace(body, "- [ ]", "- [-]", 1))
	check := command(root, "check", "--plan", "a.md")
	if check.code != 1 || !strings.Contains(check.stdout, "skip") || !strings.Contains(check.stdout, "row") {
		t.Fatalf("%+v", check)
	}
}

func TestHintsAtAndAfterLanding(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-6/3")
	testutil.Covers(t, "AGC-6/10")
	body := front("1") + "# Plan\n\n## First\n\n- [x] One\n\n## Second\n\n```ratchet\nafter_landing: true\n```\n\n- [ ] Two\n- [ ] Three\n"
	root := tree(t, map[string]string{"a.md": body})
	first, second := stepID(t, body, "First"), stepID(t, body, "Second")
	two, three := todoID(t, body, "Two"), todoID(t, body, "Three")
	hint := hintLine(t, command(root, "done", first, "--plan", "a.md"))
	if !strings.Contains(hint, "ready to land") || !strings.Contains(hint, "Ask the user whether to commit") {
		t.Fatal(hint)
	}
	succeeded(t, command(root, "start", two, "--plan", "a.md"))
	hint = hintLine(t, command(root, "done", two, "--plan", "a.md"))
	if !strings.HasPrefix(hint, "ratchet start "+three+" --plan a.md") {
		t.Fatal(hint)
	}
	succeeded(t, command(root, "start", three, "--plan", "a.md"))
	succeeded(t, command(root, "done", three, "--plan", "a.md"))
	hint = hintLine(t, command(root, "done", second, "--plan", "a.md"))
	if !strings.Contains(hint, "plan is finished") || !strings.Contains(hint, "Ask the user whether to commit") {
		t.Fatal(hint)
	}

	body = strings.Replace(body, "```ratchet\nafter_landing: true\n```\n\n", "", 1)
	put(t, root+"/a.md", body)
	first, second = stepID(t, body, "First"), stepID(t, body, "Second")
	hint = hintLine(t, command(root, "done", first, "--plan", "a.md"))
	if !strings.HasPrefix(hint, "ratchet start "+second+" --plan a.md") || strings.Contains(hint, "commit") {
		t.Fatal(hint)
	}
}

func TestReadyToLandHintWaitsForDependencies(t *testing.T) {
	t.Parallel()
	body := front("1", "depends_on: [p-22222222]") + "# Plan\n\n## First\n\n- [x] One\n\n## Second\n\n```ratchet\nafter_landing: true\n```\n\n- [ ] Two\n"
	body = recorded(t, body, closed("First"))
	root := tree(t, map[string]string{"a.md": body, "b.md": plain1("2")})
	var detail api.Detail
	got := command(root, "list", "a.md", "--dir", ".", "--json")
	succeeded(t, got)
	decode(t, got.stdout, &detail)
	if !detail.ReadyToLand || len(detail.WaitingOn) == 0 {
		t.Fatalf("expected both ready to land and a waiting dependency: %+v", detail.PlanFacts)
	}
	hint := hintLine(t, command(root, "list", "a.md", "--dir", "."))
	if !strings.Contains(hint, "p-22222222") || strings.Contains(hint, "ratchet start") {
		t.Fatal(hint)
	}
}

func TestNewPlanGetsAHintOutsideTheCurrentScope(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"draft.md": "# Draft\n"})
	for _, args := range [][]string{{"new.md"}, {"draft.md"}, {"another.md", "--plan", "new.md"}} {
		hint := hintLine(t, command(root, append([]string{"plan", "init"}, args...)...))
		_, listed, ok := strings.Cut(hint, ", then ")
		if !ok || !strings.HasPrefix(listed, "ratchet list ") {
			t.Fatal(hint)
		}
		succeeded(t, command(root, printedArgs(t, listed)...))
	}
}

func TestQualifiedDoneHintsForTheStepThatWaitsForAcks(t *testing.T) {
	t.Parallel()
	body := front("1") + "# Plan\n\n## First\n\n- [/] One\n\n## Second\n\n```ratchet\nacks: [review]\n```\n\n- [x] Two\n"
	root := tree(t, map[string]string{"a.md": body})
	step := stepID(t, body, "Second")
	hint := hintLine(t, command(root, "done", "p-11111111:"+step, "--plan", "a.md"))
	if !strings.Contains(hint, "ratchet plan append ack "+step+" review") {
		t.Fatal(hint)
	}
}

// landingGit accepts the snapshot needed for start. Any other git operation
// fails the test, since starting the step never checks whether work landed.
type landingGit struct {
	git.Git
	repo string
	t    *testing.T
}

func (g landingGit) Fingerprint(_ context.Context, repo string, _ git.FingerprintOptions) (string, error) {
	if repo != g.repo {
		g.t.Fatalf("fingerprinted %s, wanted %s", repo, g.repo)
	}
	return strings.Repeat("1", 40), nil
}

func (g landingGit) Head(context.Context, string) (git.Head, error) {
	g.t.Fatal("starting an after-landing todo checked HEAD")
	return git.Head{}, nil
}

func TestThirdStepStartsAfterLandingWithoutCheckingABranch(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-6/2")
	body := front("1", "repos: [app]") + "# Plan\n\n## First\n\n- [x] One\n\n## Second\n\n- [x] Two\n\n" +
		"## Third\n\n```ratchet\nafter_landing: true\n```\n\n- [ ] Landed\n"
	body = recorded(t, body, closed("First"), closed("Second"))
	root := tree(t, map[string]string{"a.md": body})
	repo := root + "/app"
	put(t, repo+"/.git/HEAD", "ref: refs/heads/feature\n")
	put(t, root+"/ratchet.json", `{"version":1,"workspace":{"repos":{"app":"app"}}}`)
	todo := todoID(t, body, "Landed")
	got := session(root, nil, landingGit{repo: repo, t: t}, "start", todo, "--plan", "a.md")
	succeeded(t, got)
	if !strings.Contains(readFile(t, root+"/a.md"), "- [/] Landed") {
		t.Fatal("the todo was not started")
	}
	rows := written(t, root+"/a.md")
	start := rows[len(rows)-1]
	if fingerprint := start.Trees["app"]; start.Step != stepID(t, body, "Third") || fingerprint == nil || *fingerprint != strings.Repeat("1", 40) {
		t.Fatalf("start row: %+v", start)
	}
}
