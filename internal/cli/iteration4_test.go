package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// The gate shown by listing, the gate in JSON, and the commands a close runs
// are the same list in the same order (GATE-1).
func TestGateResolutionIsTheSameEverywhere(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-1/1")
	testutil.Covers(t, "GATE-1/2")
	body := front("1", "repos: [app, web]",
		"gates:\n  - run: true\n    repo: app\n  - run: echo plan\n    repo: web") +
		"# Plan\n\n## Step\n\n```ratchet\ngates:\n  - run: true\n    repo: app\n  - run: echo step\n    repo: app\n    dir: ./app\n```\n\n- [ ] Do it\n"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app", "web": "web"}}}`,
		"w/plans/a.md":   body,
		"w/app/f":        "",
		"w/web/f":        "",
	})
	step := stepID(t, body, "Step")
	want := []api.GateRun{
		{
			Command: "true",
			Repo:    "app",
			Dir:     ".",
		},
		{
			Command: "echo plan",
			Repo:    "web",
			Dir:     ".",
		},
		{
			Command: "echo step",
			Repo:    "app",
			Dir:     "app",
		},
	}
	var detail api.Detail
	decode(t, holds(t, root+"/w", nil, "list", "a", "--json"), &detail)
	if len(detail.Steps) != 1 || len(detail.Steps[0].Gates) != len(want) {
		t.Fatalf("%+v", detail.Steps)
	}
	for i, gate := range detail.Steps[0].Gates {
		if gate.Command != want[i].Command || gate.Repo != want[i].Repo || gate.Dir != want[i].Dir {
			t.Errorf("detail gate %d: %+v, want %+v", i, gate, want[i])
		}
	}
	var gated api.GateResult
	decode(t, gateCommand(root+"/w", "gate", step, "--json").stdout, &gated)
	if len(gated.Gates) != len(want) {
		t.Fatalf("%+v", gated.Gates)
	}
	for i, run := range gated.Gates {
		if run.Command != want[i].Command || run.Repo != want[i].Repo || run.Dir != want[i].Dir {
			t.Errorf("gate run %d: %+v, want %+v", i, run, want[i])
		}
	}
	succeeded(t, gateCommand(root+"/w", "start", step))
	var closed api.Results
	decode(t, gateCommand(root+"/w", "done", step, "--json").stdout, &closed)
	if len(closed.Results) != 1 || closed.Results[0].Close == nil || len(closed.Results[0].Close.Gates) != len(want) {
		t.Fatalf("%+v", closed)
	}
	for i, run := range closed.Results[0].Close.Gates {
		if run.Command != want[i].Command || run.Repo != want[i].Repo || run.Dir != want[i].Dir {
			t.Errorf("close gate %d: %+v, want %+v", i, run, want[i])
		}
	}
}

// A step block that does not parse shows the error in listing and JSON, and
// its close is refused (GATE-1, FMT-10).
func TestAnUnreadableStepBlockShowsTheErrorEverywhere(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-1/2")
	body := front("1") + "# Plan\n\n## Step\n\n```ratchet\nunknown: 1\n```\n\n- [x] Do it\n"
	root := tree(t, map[string]string{"a.md": body})
	step := stepID(t, body, "Step")
	var detail api.Detail
	decode(t, holds(t, root, nil, "list", "a", "--dir", ".", "--json"), &detail)
	if detail.Steps[0].Error == nil || detail.Steps[0].Error.Code != api.CodeUnreadableBlock {
		t.Fatalf("%+v", detail.Steps[0])
	}
	if got := command(root, "list", "a", "--dir", "."); !strings.Contains(got.stdout, "gate unknown") {
		t.Fatalf("%s", got.stdout)
	}
	_ = refusalOf(t, command(root, "gate", step, "--dir", ".", "--json"), api.CodeUnreadableBlock)
	_ = refusalOf(t, command(root, "done", step, "--dir", ".", "--json"), api.CodeUnreadableBlock)
}

// A close refused for an open todo prints no line about running commands,
// and a close with two commands prints the count, then two results (AGC-15).
func TestClosePrintsTheCountBeforeItsResults(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-15/1")
	body := front("1", "repos: [app]",
		"gates:\n  - run: true\n    repo: app\n  - run: true\n    repo: app\n    dir: sub") +
		"# Plan\n\n## Step\n\n- [ ] Do it\n"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"w/plans/a.md":   body,
		"w/app/sub/f":    "",
	})
	step := stepID(t, body, "Step")
	refused := gateCommand(root+"/w", "done", step)
	if refused.code == 0 || strings.Contains(refused.stderr, "running ") {
		t.Fatalf("a refused close printed a count: %+v", refused)
	}
	succeeded(t, gateCommand(root+"/w", "start", step))
	got := gateCommand(root+"/w", "done", step)
	if first, _, _ := strings.Cut(got.stderr, "\n"); first != "ratchet: running 2 commands" {
		t.Fatalf("the count is not the first line:\n%s", got.stderr)
	}
	if strings.Count(got.stdout, "  true  (app, ") != 2 {
		t.Fatalf("stdout does not hold two results:\n%s", got.stdout)
	}
}

// After done on the final todo of a step with an ack, the hint is ratchet
// done on the step; after that close, it hands back naming the ack (AGC-6).
func TestAckHintAfterTheFinalTodo(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-6/1")
	body := front("1") + "# Plan\n\n## Step\n\n```ratchet\nacks: [{name: tearout-matched, claim: the tearout matches}]\n```\n\n- [x] Do it\n"
	root := tree(t, map[string]string{"a.md": body})
	step := stepID(t, body, "Step")
	hint := hintLine(t, command(root, "done", todoID(t, body, "Do it"), "--plan", "a.md"))
	if hint != "ratchet done "+step+" --plan a.md to prepare the step for acks" {
		t.Fatal(hint)
	}
	hint = hintLine(t, command(root, "done", step, "--plan", "a.md"))
	if !strings.Contains(hint, "stop and hand back") || !strings.Contains(hint, "ratchet plan append ack "+step+" tearout-matched") {
		t.Fatal(hint)
	}
}

// After a step waiting for acks is reopened with a reason, the hint gives
// that reason before it names ratchet done (AGC-6).
func TestReopenedStepHintGivesTheReason(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-6/9")
	body := front("1") + "# Plan\n\n## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] Do it\n"
	body = recorded(t, body, closed("Step"))
	root := tree(t, map[string]string{"a.md": body})
	step := stepID(t, body, "Step")
	succeeded(t, command(root, "plan", "append", "reopen", step, "-m", "the rows are wrong", "--plan", "a.md"))
	hint := hintLine(t, command(root, "list", "a", "--plan", "a.md"))
	if !strings.Contains(hint, "the rows are wrong") || strings.Index(hint, "the rows are wrong") > strings.Index(hint, "ratchet done "+step) {
		t.Fatal(hint)
	}
}

// A todo started out of order can be finished, reset and skipped, and its
// step closes once its gates pass (ORD-2).
func TestOutOfOrderTodoCanBeFinishedResetSkippedAndClosed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-2/1")
	body := front("1") + "# Plan\n\n## One\n\n- [ ] a\n\n## Two\n\n- [ ] b\n"
	root := tree(t, map[string]string{"a.md": body})
	two := todoID(t, body, "b")
	succeeded(t, command(root, "start", two, "--dir", ".", "--out-of-order"))
	succeeded(t, command(root, "done", two, "--dir", "."))
	succeeded(t, command(root, "reset", two, "--dir", "."))
	succeeded(t, command(root, "skip", two, "-m", "not needed", "--dir", "."))
	succeeded(t, command(root, "done", stepID(t, body, "Two"), "--dir", "."))
}

// Reopening an earlier step leaves later steps closed, and leaves a later
// step's started todos in progress (ORD-5).
func TestReopeningAnEarlierStepLeavesLaterSteps(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-5/1")
	testutil.Covers(t, "ORD-5/2")
	body := front("1") + "# Plan\n\n" + steps("x", "x", "x")
	root := tree(t, map[string]string{"a.md": body})
	for _, title := range []string{"Step 1", "Step 2", "Step 3"} {
		succeeded(t, command(root, "done", stepID(t, body, title), "--dir", "."))
	}
	succeeded(t, command(root, "plan", "append", "reopen", stepID(t, body, "Step 1"), "-m", "again", "--dir", "."))
	var detail api.Detail
	decode(t, holds(t, root, nil, "list", "a", "--dir", ".", "--json"), &detail)
	if detail.Steps[0].Status != "working" || detail.Steps[1].Status != "closed" || detail.Steps[2].Status != "closed" {
		t.Fatalf("%+v", detail.Steps)
	}

	body = front("1") + "# Plan\n\n## One\n\n- [x] a\n\n## Two\n\n- [ ] b\n- [ ] c\n"
	root = tree(t, map[string]string{"a.md": body})
	succeeded(t, command(root, "done", stepID(t, body, "One"), "--dir", "."))
	succeeded(t, command(root, "start", todoID(t, body, "b"), "--dir", "."))
	succeeded(t, command(root, "plan", "append", "reopen", stepID(t, body, "One"), "-m", "again", "--dir", "."))
	decode(t, holds(t, root, nil, "list", "a", "--dir", ".", "--json"), &detail)
	if detail.Steps[1].Todos[0].State != "in-progress" {
		t.Fatalf("%+v", detail.Steps[1].Todos)
	}
	got := command(root, "start", todoID(t, body, "c"), "--dir", ".")
	if got.code != 1 || !strings.Contains(got.stderr, stepID(t, body, "One")) {
		t.Fatalf("%+v", got)
	}
}

// A block in a section after a step that has no todo is reported by check,
// a ready mark is refused, and the step closes normally (FMT-10).
func TestBlockOutsideAStep(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-10/3")
	body := front("1") + "# Plan\n\n## Step\n\n- [x] Do it\n\n## Notes\n\n```ratchet\ngates: [make]\n```\n"
	root := tree(t, map[string]string{"a.md": body})
	check := command(root, "check", "--plan", "a.md")
	if check.code != 1 || !strings.Contains(check.stdout, "a.md:14: block-outside-step") {
		t.Fatalf("%+v", check)
	}
	_ = refusalOf(t, command(root, "plan", "append", "ready", "a.md", "--plan", "a.md", "--json"), api.CodePlanHasFindings)
	succeeded(t, command(root, "done", stepID(t, body, "Step"), "--plan", "a.md"))
}

// Following the hints from list finishes a two-step plan, one with a gate
// and one with an ack, under each way of naming the scope (AGC-7).
func TestFollowingHintsFinishesATwoStepPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-7/1")
	body := front("1", "repos: [app]", "gates: [true]") + "# Plan\n\n" +
		"## Build\n\n- [ ] Build it\n\n" +
		"## Review\n\n```ratchet\nacks: [{name: reviewed, claim: the build is right}]\n```\n\n- [ ] Review it\n"
	for _, scope := range []struct {
		name  string
		files map[string]string
		dir   string
		plan  string
		args  []string
	}{
		{
			name: "plan",
			files: map[string]string{
				"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
				"w/plans/a.md":   body,
				"w/app/f":        "",
			},
			dir:  "w",
			plan: "plans/a.md",
			args: []string{"--plan", "plans/a.md"},
		},
		{
			name: "dir",
			files: map[string]string{
				"ratchet.json": `{"version": 1, "workspace": {"plans": ["."], "repos": {"app": "app"}}}`,
				"a.md":         body,
				"app/f":        "",
			},
			dir:  ".",
			plan: "a",
			args: []string{"--dir", "."},
		},
		{
			name: "workspace",
			files: map[string]string{
				"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
				"w/plans/a.md":   body,
				"w/app/f":        "",
			},
			dir:  "w",
			plan: "a",
			args: nil,
		},
	} {
		t.Run(scope.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, scope.files)
			dir := root
			if scope.dir != "." {
				dir = root + "/" + scope.dir
			}
			list := append([]string{"list", scope.plan}, scope.args...)
			for range 20 {
				hint := hintLine(t, gateCommand(dir, list...))
				if strings.Contains(hint, "finished") {
					// The hand-back was answered as a user would, with --by
					// user, so the ack row says so.
					planPath := dir + "/a.md"
					if scope.name != "dir" {
						planPath = dir + "/plans/a.md"
					}
					for _, row := range written(t, planPath) {
						if row.Event == plan.EventAck && row.By != plan.RoleUser {
							t.Fatalf("ack recorded by %q", row.By)
						}
					}
					return
				}
				var printed string
				switch {
				case strings.Contains(hint, "After approval: "):
					printed, _ = strings.CutPrefix(hint, "stop and hand back to the user for ")
					_, printed, _ = strings.Cut(printed, "After approval: ")
					printed += " --by user"
				case strings.Contains(hint, ", then ratchet "):
					_, printed, _ = strings.Cut(hint, ", then ")
				default:
					printed = hint
				}
				if before, _, found := strings.Cut(printed, " to "); found {
					printed = before
				}
				got := gateCommand(dir, printedArgs(t, printed)...)
				if got.code != 0 {
					t.Fatalf("hint %q ran %q: %d\n%s\n%s", hint, printed, got.code, got.stdout, got.stderr)
				}
			}
			t.Fatal("the hints did not finish the plan")
		})
	}
}

// With commits set to agent in the user's defaults and user in the workspace
// file, the hint after the last close asks for the user's word, the hint
// after an earlier close names the next step and no commit, and list on the
// finished plan does not ask (AGC-8).
func TestCommitsSettingHintsFollowTheWorkspace(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-8/3")
	body := front("1") + "# Plan\n\n" + steps("x", " ")
	root := tree(t, map[string]string{
		"ratchet.json":                `{"version": 1, "workspace": {"plans": ["."], "commits": "user"}}`,
		"a.md":                        body,
		"config/ratchet/ratchet.json": `{"version": 1, "workspace": {"commits": "agent"}}`,
	})
	run := func(args ...string) ran {
		return session(root, []string{"XDG_CONFIG_HOME=" + root + "/config"}, nil, args...)
	}
	hint := hintLine(t, run("done", stepID(t, body, "Step 1"), "--dir", "."))
	if !strings.HasPrefix(hint, "ratchet start "+stepID(t, body, "Step 2")) || strings.Contains(hint, "commit") {
		t.Fatal(hint)
	}
	succeeded(t, run("start", todoID(t, body, "Todo 2"), "--dir", "."))
	succeeded(t, run("done", todoID(t, body, "Todo 2"), "--dir", "."))
	hint = hintLine(t, run("done", stepID(t, body, "Step 2"), "--dir", "."))
	if !strings.Contains(hint, "Ask the user whether to commit") {
		t.Fatal(hint)
	}
	hint = hintLine(t, run("list", "a", "--dir", "."))
	if strings.Contains(hint, "Ask the user whether to commit") {
		t.Fatal(hint)
	}
}

// While a run holds the plan, the hint after the final todo of a step with
// an ack names no ack command, and with commits set to agent it mentions no
// committing (AGC-8).
func TestHintsWhileARunHoldsThePlanNameNoAckOrCommit(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-8/2")
	testutil.Covers(t, "AGC-8/4")
	body := front("1") + "# Plan\n\n## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] Do it\n"
	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["."], "commits": "agent"}}`,
		"a.md":         body,
	})
	state := root + "/state"
	locks := engine.RunLocks{Dir: state + "/ratchet"}
	release, err := locks.Acquire(t.Context(), root+"/a.md", os.Getpid(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()
	run := func(args ...string) ran {
		return session(root, []string{"XDG_STATE_HOME=" + state}, nil, args...)
	}
	hint := hintLine(t, run("done", todoID(t, body, "Do it"), "--dir", "."))
	if strings.Contains(hint, "append ack") || strings.Contains(hint, "commit") {
		t.Fatal(hint)
	}
}

// Sample documents for an unknown ID, a park, a failed gate, a step left
// waiting for an ack, and a step whose gate has not run decode into the
// published types with every required field present (AGC-13).
func TestSampleJSONDocumentsDecode(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-13/6")
	samples := map[string]any{
		"unknown-id.json":      &api.ErrorDocument{},
		"parked.json":          &api.Results{},
		"failed-gate.json":     &api.GateResult{},
		"waiting-for-ack.json": &api.Results{},
		"gate-not-run.json":    &api.Detail{},
	}
	for name, into := range samples {
		content, err := os.ReadFile("testdata/json-samples/" + name)
		if err != nil {
			t.Fatal(err)
		}
		decode(t, string(content), into)
	}
}

// Where agents commit, the hint after a step closes says to commit its
// work, and names no git command (AGC-6).
func TestAgentCommitsHintAfterAClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-6/4")
	body := front("1") + "# Plan\n\n" + steps("x", " ")
	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["."], "commits": "agent"}}`,
		"a.md":         body,
	})
	hint := hintLine(t, command(root, "done", stepID(t, body, "Step 1"), "--dir", "."))
	if !strings.Contains(hint, "Commit the step's work, including the plan file.") || strings.Contains(hint, "git") {
		t.Fatal(hint)
	}
}

// A gate whose repository maps to a folder outside git runs on every close,
// and listing the plan says its pass will not be reused (DIS-6).
func TestAGateOutsideGitRunsOnEveryClose(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-6/8")
	body := front("1", "repos: [app]", "gates: [\"echo ran >> ../count\"]") + "# Plan\n\n## Step\n\n- [ ] Do it\n"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"w/plans/a.md":   body,
		"w/app/f":        "",
	})
	step := stepID(t, body, "Step")
	var detail api.Detail
	decode(t, holds(t, root+"/w", nil, "list", "a", "--json"), &detail)
	if detail.Steps[0].Gates[0].NotReusable == "" {
		t.Fatalf("%+v", detail.Steps[0].Gates)
	}
	succeeded(t, gateCommand(root+"/w", "start", step))
	succeeded(t, gateCommand(root+"/w", "done", step))
	succeeded(t, gateCommand(root+"/w", "plan", "append", "reopen", step, "-m", "again"))
	succeeded(t, gateCommand(root+"/w", "done", step))
	if got := readFile(t, root+"/w/count"); strings.Count(got, "ran") != 2 {
		t.Fatalf("the gate ran %d times, want 2:\n%s", strings.Count(got, "ran"), got)
	}
}
