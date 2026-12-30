package cli

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// written returns the rows of the plan's record, without their times and lines,
// which a test cannot give.
func written(t *testing.T, path string) []plan.Row {
	t.Helper()
	p := plan.Parse([]byte(content(t, path)))
	if len(p.Errors) > 0 {
		t.Fatalf("%s: %v", path, p.Errors)
	}
	for i := range p.Rows {
		if p.Rows[i].At.IsZero() {
			t.Errorf("row %d has no time", i)
		}
		p.Rows[i].At, p.Rows[i].Line = at(0), 0
	}
	return p.Rows
}

func TestEachEventAppendsItsRow(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n"
	step := stepID(t, body, "S")
	shut := recorded(t, body, closed("S"))
	blocked := recorded(t, body, plan.Row{
		Event:  plan.EventBlock,
		By:     plan.RoleUser,
		Step:   "S",
		Reason: "r",
	})
	parked := recorded(t, body, plan.Row{
		Event:  plan.EventPark,
		By:     plan.RoleUser,
		Reason: "r",
	})
	hashes, err := status.Hash(plan.Parse([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	// row is a row of the event by a user through a tool.
	row := func(event plan.Event, with plan.Row) plan.Row {
		with.At, with.Event, with.By, with.Via = at(0), event, plan.RoleUser, "boss"
		return with
	}
	for name, c := range map[string]struct {
		content string
		args    []string
		want    plan.Row
		prints  string
	}{
		"ready": {
			content: body,
			args:    []string{"ready", "a.md"},
			want: row(plan.EventReady, plan.Row{
				Contract: hashes.Contract,
				Text:     hashes.Text,
			}),
			prints: "a.md  marked ready  (ready, not started)\n" +
				"  note: the step " + step + " \"S\" has no gate command and no ack, so it closes on done alone\n",
		},
		"unready": {
			content: body,
			args:    []string{"unready", "a", "-m", "changes asked for"},
			want:    row(plan.EventUnready, plan.Row{Reason: "changes asked for"}),
			prints:  "a  marked unready  (draft, not started)\n",
		},
		"unready with no reason": {
			content: body,
			args:    []string{"unready", "a.md"},
			want:    row(plan.EventUnready, plan.Row{}),
			prints:  "a.md  marked unready  (draft, not started)\n",
		},
		"unready with a blank reason": {
			content: body,
			args:    []string{"unready", "a.md", "-m", "  "},
			want:    row(plan.EventUnready, plan.Row{}),
			prints:  "a.md  marked unready  (draft, not started)\n",
		},
		"park by ID": {
			content: body,
			args:    []string{"park", planID("1"), "-m", "dropped"},
			want:    row(plan.EventPark, plan.Row{Reason: "dropped"}),
			prints:  planID("1") + "  parked  (draft, parked)\n",
		},
		"unpark": {
			content: parked,
			args:    []string{"unpark", "a.md", "-m", "wanted again"},
			want:    row(plan.EventUnpark, plan.Row{Note: "wanted again"}),
			prints:  "a.md  unparked  (draft, not started)\n",
		},
		"block": {
			content: body,
			args:    []string{"block", step, "--message", "no access"},
			want: row(plan.EventBlock, plan.Row{
				Step:   step,
				Title:  "S",
				Reason: "no access",
			}),
			prints: step + "  blocked  (open -> working)  a.md\n",
		},
		"unblock": {
			content: blocked,
			args:    []string{"unblock", planID("1") + ":" + step, "-m", "granted"},
			want: row(plan.EventUnblock, plan.Row{
				Step:  step,
				Title: "S",
				Note:  "granted",
			}),
			prints: planID("1") + ":" + step + "  unblocked  (working)  a.md\n",
		},
		"reopen": {
			content: shut,
			args:    []string{"reopen", step, "-m", "a review asked for a fix"},
			want: row(plan.EventReopen, plan.Row{
				Step:   step,
				Title:  "S",
				Reason: "a review asked for a fix",
			}),
			prints: step + "  reopened  (closed -> working)  a.md\n",
		},
		"reopen a step that waits for acks": {
			content: recorded(t, body, plan.Row{
				Event:  plan.EventChecked,
				Step:   "S",
				Relied: []plan.Relied{},
				Trees:  map[string]*string{},
			}),
			args: []string{"reopen", step, "-m", "no"},
			want: row(plan.EventReopen, plan.Row{
				Step:   step,
				Title:  "S",
				Reason: "no",
			}),
			prints: step + "  reopened  (working)  a.md\n",
		},
	} {
		root := tree(t, map[string]string{"a.md": c.content})
		before := written(t, root+"/a.md")
		args := append(append([]string{"plan", "append"}, c.args...), "--dir", ".", "--by", "user", "--via", "boss")

		got := command(root, args...)

		if got.code != 0 || got.stderr != "" || withoutHint(got.stdout) != c.prints {
			t.Errorf("%s: %d\n%q\n%q\nwant %q", name, got.code, got.stderr, got.stdout, c.prints)
			continue
		}
		rows := written(t, root+"/a.md")
		if len(rows) != len(before)+1 || !reflect.DeepEqual(rows[len(rows)-1], c.want) {
			t.Errorf("%s: got %+v\nwant %+v", name, rows, c.want)
		}
		if !strings.HasPrefix(content(t, root+"/a.md"), body) {
			t.Errorf("%s: the text above the record changed", name)
		}
	}
}

func TestTheJSONOfAnAppend(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n"
	step := stepID(t, body, "S")
	root := tree(t, map[string]string{"a.md": body})

	code, got := results(t, root, "plan", "append", "ready", "a", "--dir", ".")
	want := api.Result{
		ID:     "a",
		OK:     true,
		Kind:   api.ItemKindPlan,
		Plan:   "a.md",
		Before: &api.ItemState{Approval: "draft", Work: "not started"},
		After:  &api.ItemState{Approval: "ready", Work: "not started"},
		Notes:  []string{"the step " + step + " \"S\" has no gate command and no ack, so it closes on done alone"},
	}
	if code != 0 || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("got %d %+v", code, got)
	}
	code, got = results(t, root, "plan", "append", "block", step, "-m", "r", "--dir", ".")
	want = api.Result{
		ID:     step,
		OK:     true,
		Kind:   api.ItemKindStep,
		Plan:   "a.md",
		Before: &api.ItemState{Status: "open"},
		After:  &api.ItemState{Status: "working"},
	}
	if code != 0 || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("got %d %+v", code, got)
	}
}

func TestAReadyMarkNamesEachStepThatDoneAloneCloses(t *testing.T) {
	t.Parallel()

	body := front("1", "repos: [api]") + source(t, "gated_steps.md")
	root := tree(t, map[string]string{"a.md": body})

	out := holds(t, root, []string{"note: the step " + stepID(t, body, "Bare")}, "plan", "append", "ready", "a.md", "--dir", ".")

	if strings.Count(out, "note:") != 1 {
		t.Errorf("got %q", out)
	}
}

func TestAReadyMarkOfAPlanWithFindings(t *testing.T) {
	t.Parallel()

	head := front("1") + "# A\n\n"
	open := head + "## S\n\n- [ ] a\n"
	other := func(digit, dependsOn string) string {
		return front(digit, "depends_on: ["+dependsOn+"]") + "# B\n\n## S\n\n- [ ] a\n"
	}
	for name, c := range map[string]struct {
		files map[string]string
		code  api.Code
		holds []string
		// whole is set where the command is refused before it has a result.
		whole bool
	}{
		"front matter that cannot be read": {
			whole: true,
			files: map[string]string{"a.md": front("1", "colour: red") + "# A\n"},
			code:  api.CodeUnreadablePlan,
			holds: []string{"colour"},
		},
		"two todos with one ID": {
			whole: true,
			files: map[string]string{"a.md": head + "## S\n\n- [ ] a\n- [ ] a\n"},
			code:  api.CodeUnreadablePlan,
			holds: []string{"both have the ID"},
		},
		"a copy that cannot be read": {
			whole: true,
			files: map[string]string{
				"a.md": head + "## S\n\n- [ ] a\n- [ ] a\n",
				"b.md": open,
			},
			code:  api.CodeUnreadablePlan,
			holds: []string{"both have the ID"},
		},
		"a bad row": {
			files: map[string]string{"a.md": open + "\n## Record\n\n```ratchet-record\n{}\n```\n"},
			code:  api.CodePlanHasFindings,
			holds: []string{"bad-row"},
		},
		"a block that cannot be read, and a mark": {
			files: map[string]string{"a.md": head + "## S\n\n```ratchet\nnope: 1\n```\n\n- [?] a\n- [ ] b\n"},
			code:  api.CodePlanHasFindings,
			holds: []string{"line 11: unreadable-block: ", "unknown-mark"},
		},
		"a block outside a step": {
			files: map[string]string{"a.md": head + "```ratchet\ngates: [x]\n```\n\n## S\n\n- [ ] a\n"},
			code:  api.CodePlanHasFindings,
			holds: []string{"block-outside-step"},
		},
		"a skip with no row": {
			files: map[string]string{"a.md": head + "## S\n\n- [-] a\n"},
			code:  api.CodePlanHasFindings,
			holds: []string{"skip-missing"},
		},
		"a step after an after-landing one": {
			files: map[string]string{"a.md": head + "## S\n\n```ratchet\nafter_landing: true\n```\n\n- [ ] a\n\n## T\n\n- [ ] b\n"},
			code:  api.CodePlanHasFindings,
			holds: []string{"after-landing-order"},
		},
		"a dependency that no plan is": {
			files: map[string]string{"a.md": other("1", planID("9"))},
			code:  api.CodePlanHasFindings,
			holds: []string{"dependency-unknown"},
		},
		"a dependency on itself": {
			files: map[string]string{"a.md": other("1", planID("1"))},
			code:  api.CodePlanHasFindings,
			holds: []string{"dependency-self"},
		},
		"a cycle": {
			files: map[string]string{
				"a.md": other("1", planID("2")),
				"b.md": other("2", planID("1")),
			},
			code:  api.CodePlanHasFindings,
			holds: []string{"dependency-cycle"},
		},
		"a copy": {
			files: map[string]string{
				"a.md": open,
				"b.md": open,
			},
			code:  api.CodePlanHasFindings,
			holds: []string{"duplicate-plan-id", "b.md"},
		},
	} {
		root := tree(t, c.files)
		var refusal api.Refusal
		if args := []string{"plan", "append", "ready", "a.md", "--dir", "."}; c.whole {
			refusal = refusedWhole(t, root, args...)
		} else {
			code, got := results(t, root, args...)
			if code != 1 || len(got) != 1 || got[0].OK || got[0].Error == nil || got[0].After != nil {
				t.Errorf("%s: %d %+v", name, code, got)
				continue
			}
			refusal = *got[0].Error
		}
		if refusal.Code != c.code || refusal.Path != "a.md" || !slices.Equal(refusal.Fix, []string{"ratchet check a.md --dir ."}) {
			t.Errorf("%s: %+v", name, refusal)
		}
		for _, part := range c.holds {
			if !strings.Contains(refusal.Message, part) {
				t.Errorf("%s: %q does not hold %q", name, refusal.Message, part)
			}
		}
		for path, was := range c.files {
			if content(t, root+"/"+path) != was {
				t.Errorf("%s: %s changed", name, path)
			}
		}
	}
}

// A finding that changes nothing a run relies on does not refuse a ready mark
// (STA-9).
func TestAReadyMarkWithAFindingThatDoesNotCount(t *testing.T) {
	t.Parallel()

	body := front("1", "group: Billing") + "# A\n\n## S\n\n- [ ] a\n"
	root := tree(t, map[string]string{
		"a.md": recorded(t, body, closed("S")),
		"b.md": front("2", "group: billing") + "# B\n",
	})
	holds(t, root, []string{"is open in a closed step"}, "list", "a.md", "--dir", ".")

	holds(t, root, []string{"a.md  marked ready"}, "plan", "append", "ready", "a.md", "--dir", ".")
}

func TestWhatPlanAppendRefuses(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n\n## Shut\n\n- [x] b\n"
	step, shut, todo := stepID(t, body, "S"), stepID(t, body, "Shut"), todoID(t, body, "a")
	root := tree(t, map[string]string{
		"a.md":       recorded(t, body, closed("Shut")),
		"broken.md":  front("2", "colour: red") + "# B\n",
		"notes.txt":  "notes\n",
		"copy/c.md":  front("3") + "# C\n",
		"copy/cc.md": front("3") + "# C\n",
	})
	for _, c := range []struct {
		args []string
		code int
		want []string
	}{
		{
			args: []string{"park", "a.md"},
			code: 1,
			want: []string{"park needs a reason", "fix: ratchet plan append park a.md -m <reason> --dir ."},
		},
		{
			args: []string{"block", step, "-m", " "},
			code: 1,
			want: []string{"block needs a reason", "fix: ratchet plan append block " + step + " -m <reason> --dir ."},
		},
		{
			args: []string{"reopen", shut},
			code: 1,
			want: []string{"reopen needs a reason"},
		},
		{
			args: []string{"reopen", step, "-m", "r"},
			code: 1,
			want: []string{step + " cannot be reopened, because the step is open"},
		},
		{
			args: []string{"block", shut, "-m", "r"},
			code: 1,
			want: []string{shut + ` cannot be blocked, because the step "Shut" is closed`, "fix: ratchet plan append reopen " + shut + " -m <reason> --dir ."},
		},
		{
			args: []string{"block", todo, "-m", "r"},
			code: 1,
			want: []string{"takes the ID of a step", "fix: ratchet list"},
		},
		{
			args: []string{"unblock", "s-000000"},
			code: 1,
			want: []string{"no item in the scope has the ID s-000000"},
		},
		{
			args: []string{"unblock", "a.md"},
			code: 1,
			want: []string{"no item in the scope has the ID a.md"},
		},
		{
			args: []string{"unpark", "none.md"},
			code: 1,
			want: []string{"none.md"},
		},
		{
			args: []string{"unready", "broken.md"},
			code: 1,
			want: []string{"colour", "fix: ratchet check broken.md --dir ."},
		},
		{
			args: []string{"park", "copy/c.md", "-m", "r"},
			code: 1,
			want: []string{"has the plan ID " + planID("3")},
		},
		{
			args: []string{"park", "a.md", "b.md", "-m", "r"},
			code: 2,
			want: []string{`unexpected argument "b.md"`},
		},
		{
			args: []string{"block"},
			code: 2,
			want: []string{"plan append block needs a step"},
		},
		{
			args: []string{"ready"},
			code: 2,
			want: []string{"plan append ready needs a plan"},
		},
		{
			args: []string{"ready", "a.md", "--by", "ratchet"},
			code: 2,
			want: []string{"--by"},
		},
		{
			args: []string{"park", "a.md", "-m", "\xff"},
			code: 2,
			want: []string{"not valid UTF-8"},
		},
		{
			args: []string{"ready", "a.md", "--via", "\xff"},
			code: 2,
			want: []string{"not valid UTF-8"},
		},
	} {
		refuses(t, root, c.code, c.want, append(append([]string{"plan", "append"}, c.args...), "--dir", ".")...)
	}
	// A plan that cannot be read stops the command before it has a result
	// (AGC-13).
	got := refusedWhole(t, root, "plan", "append", "unready", "broken.md", "--dir", ".")
	if got.Code != api.CodeUnreadablePlan {
		t.Errorf("got %+v", got)
	}
}

func TestTheWordsAroundPlanAppend(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-1/2")
	testutil.Covers(t, "AGC-5/1")

	root := tree(t, map[string]string{"a.md": front("1") + "# A\n"})
	for _, c := range []struct {
		args []string
		want string
	}{
		{
			args: []string{"lst"},
			want: `unknown command "lst"`,
		},
		{
			args: []string{"list", "--bogus"},
			want: `unknown flag "--bogus"`,
		},
		{
			args: []string{"plan", "append", "approve", "a.md"},
			want: `unknown command "plan append approve"`,
		},
		{
			args: []string{"log"},
			want: "log needs a plan",
		},
		{
			args: []string{"plan", "append"},
			want: `"plan append" needs a command after it: ready, unready, park, unpark, block, unblock, reopen`,
		},
		{
			args: []string{"plan"},
			want: `"plan" needs a command after it: init, append` + "\n",
		},
	} {
		refuses(t, root, 2, []string{c.want, "ratchet --help"}, c.args...)
	}
}

func TestFlagsComeAfterTheEvent(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-4/1")

	root := tree(t, map[string]string{"a.md": front("1") + "# A\n"})
	var overview any
	decode(t, holds(t, root, nil, "list", "--json", "--dir", "."), &overview)
	// With --json, the error object is printed on standard output.
	for _, args := range [][]string{{"--json", "list"}, {"plan", "append", "--json", "ready", "a.md"}} {
		got := command(root, args...)
		if got.code != 2 || !strings.Contains(got.stdout, "ratchet --help") || !strings.Contains(got.stdout, "comes before") {
			t.Errorf("%q: %d %q", args, got.code, got.stdout)
		}
	}
	refuses(t, root, 2, []string{`the flag "--by" comes before the end of the command`},
		"plan", "append", "--by", "user", "ack", "s-3a9f1c", "reviewed")
	refuses(t, root, 2, []string{"comes before the end of the command"}, "plan", "--by", "user", "append", "ready", "a.md")
}

func TestAParkWithNoReasonNamesTheFlag(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-4/2")

	root := tree(t, map[string]string{"a.md": "---\nratchet: 1\nplan: p-7c41e09a\n---\n\n# A\n"})

	refuses(t, root, 1, []string{"park needs a reason", "-m <reason>"},
		"plan", "append", "park", "p-7c41e09a", "--dir", ".")
}

func TestTheHelpOfPlanAppend(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{})
	got := holds(t, root, nil, "plan", "append", "--help")
	var listed []string
	for _, line := range strings.Split(got, "\n") {
		if _, rest, found := strings.Cut(line, "ratchet plan append "); found {
			listed = append(listed, rest)
		}
	}
	want := []string{
		"ready <plan>", "unready <plan>", "park <plan>", "unpark <plan>",
		"block <step>", "unblock <step>", "reopen <step>", "ack <step> <name>...",
	}
	if !slices.Equal(listed, want) || strings.Contains(got, "plan init") {
		t.Errorf("got %q", got)
	}
	holds(t, root, []string{"ratchet plan append ready <plan>"}, "plan", "append", "ready", "--help")
	holds(t, root, []string{"ratchet plan init <path>", "ratchet plan append ready <plan>"}, "plan", "--help")
}

// An unpark and an unblock with nothing to undo write nothing, and a park, a
// block and a ready mark that are repeated each write a row (FMT-8).
func TestRepeatingAnAppend(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n"
	step := stepID(t, body, "S")
	root := tree(t, map[string]string{"a.md": body})
	path := root + "/a.md"
	prints(t, root, "a.md  not parked, nothing changed  (draft, not started)\n", "plan", "append", "unpark", "a.md", "--dir", ".")
	prints(t, root, step+"  not blocked, nothing changed  (open)  a.md\n", "plan", "append", "unblock", step, "--dir", ".")
	if content(t, path) != body {
		t.Fatalf("got %q", content(t, path))
	}
	for _, args := range [][]string{
		{"park", "a.md", "-m", "one"},
		{"park", "a.md", "-m", "two"},
		{"unpark", "a.md"},
		{"block", step, "-m", "one"},
		{"block", step, "-m", "two"},
		{"ready", "a.md"},
		{"ready", "a.md"},
		{"unready", "a.md"},
		{"unready", "a.md"},
	} {
		holds(t, root, nil, append(append([]string{"plan", "append"}, args...), "--dir", ".")...)
	}
	if got := len(written(t, path)); got != 9 {
		t.Errorf("%d rows", got)
	}
}

func TestAParkedPlanRefusesEachChangeToItsWork(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n- [/] b\n\n## Shut\n\n- [x] c\n"
	step, shut := stepID(t, body, "S"), stepID(t, body, "Shut")
	open, begun := todoID(t, body, "a"), todoID(t, body, "b")
	root := tree(t, map[string]string{"a.md": recorded(t, body, closed("Shut"), plan.Row{
		Event:  plan.EventPark,
		By:     plan.RoleUser,
		Reason: "the export is dropped",
	})})
	for _, args := range [][]string{
		{"start", open},
		{"start", step},
		{"done", begun},
		{"skip", open, "-m", "r"},
		{"reset", begun},
		{"plan", "append", "block", step, "-m", "r"},
		{"plan", "append", "unblock", step},
		{"plan", "append", "reopen", shut, "-m", "r"},
	} {
		refuses(t, root, 1, []string{"parked: the export is dropped", "fix: ratchet plan append unpark a.md --dir ."},
			append(args, "--dir", ".")...)
	}
	for _, args := range [][]string{
		{"ready", "a.md"},
		{"unready", "a.md"},
		{"park", "a.md", "-m", "still"},
		{"unpark", "a.md"},
		{"block", step, "-m", "r"},
	} {
		holds(t, root, nil, append(append([]string{"plan", "append"}, args...), "--dir", ".")...)
	}
}

// The commands that the refusals of a closed step and of a parked plan print
// are run as they are printed.
func TestThePrintedFixesOfPlanAppendRun(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n"
	todo, step := todoID(t, body, "a"), stepID(t, body, "S")
	root := tree(t, map[string]string{"a.md": recorded(t, body, closed("S"), plan.Row{
		Event:  plan.EventPark,
		By:     plan.RoleUser,
		Reason: "r",
	})})
	run := func(fix string) {
		t.Helper()
		words := strings.Fields(strings.ReplaceAll(fix, "<reason>", "again"))
		holds(t, root, nil, words[1:]...)
	}
	fix := func(args ...string) {
		t.Helper()
		code, got := results(t, root, append(args, "--dir", ".")...)
		if code != 1 || len(got) != 1 || got[0].Error == nil || len(got[0].Error.Fix) != 1 {
			t.Fatalf("%q: %d %+v", args, code, got)
		}
		run(got[0].Error.Fix[0])
	}
	fix("start", todo)
	fix("start", todo)
	holds(t, root, []string{todo + "  open -> in-progress"}, "start", todo, "--dir", ".")
	if got := rows(t, root+"/a.md", plan.EventReopen); len(got) != 1 || got[0].Step != step {
		t.Errorf("got %+v", got)
	}
}

// What a ready mark approved is not changed by the rows that follow it.
func TestAPlanStaysReadyThroughItsCommands(t *testing.T) {
	t.Parallel()

	body := front("1") + "# A\n\n## S\n\n- [ ] a\n- [ ] b\n"
	step, a, b := stepID(t, body, "S"), todoID(t, body, "a"), todoID(t, body, "b")
	root := tree(t, map[string]string{"a.md": body})
	for _, args := range [][]string{
		{"plan", "append", "ready", "a.md"},
		{"start", a},
		{"done", a},
		{"skip", b, "-m", "r"},
		{"reset", a},
		{"plan", "append", "block", step, "-m", "r"},
		{"plan", "append", "unblock", step},
		{"plan", "append", "park", "a.md", "-m", "r"},
		{"plan", "append", "unpark", "a.md"},
	} {
		holds(t, root, nil, append(args, "--dir", ".")...)
		code, got := results(t, root, "plan", "append", "unpark", "a.md", "--dir", ".")
		if code != 0 || got[0].After.Approval != status.ApprovalReady.String() {
			t.Errorf("after %q: %+v", args, got[0].After)
		}
	}
}

func TestWhoAReadyRowIsFrom(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-3/1")

	_, terminal := openTerminal(t)
	root := tree(t, map[string]string{"a.md": front("1") + "# A\n"})

	got := with(Process{Stdin: terminal, Env: []string{"CLAUDECODE=1"}}, root, "plan", "append", "ready", "a.md", "--dir", ".")

	if got.code != 0 {
		t.Fatal(got.stderr)
	}
	if rows := rows(t, root+"/a.md", plan.EventReady); len(rows) != 1 || rows[0].By != plan.RoleAgent {
		t.Errorf("got %+v", rows)
	}
}

// With a plan of the scope that cannot be read, the item that was meant may be
// in it, so the command that is printed is the overview.
func TestTheListOfAMissedIDWithAPlanThatCannotBeRead(t *testing.T) {
	t.Parallel()

	readable := front("2") + "# B\n\n## S\n\n- [ ] b\n"
	step := stepID(t, readable, "S")
	root := tree(t, map[string]string{
		"p/a.md": front("1", "colour: red") + "# A\n\n## S\n\n- [ ] a\n",
		"p/b.md": readable,
	})
	for _, args := range [][]string{
		{"reset", step},
		{"done", "s-2dbc36"},
		{"start", "t-000000"},
	} {
		got := command(root, append(args, "--dir", "p")...)
		if got.code != 1 || !strings.Contains(got.stderr, "fix: ratchet list --dir p\n") {
			t.Errorf("%q: %d %q", args, got.code, got.stderr)
		}
	}
}
