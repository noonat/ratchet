package status_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// The IDs of the plans in a set.
const (
	idA = "p-aaaaaaaa"
	idB = "p-bbbbbbbb"
	idC = "p-cccccccc"
	idD = "p-dddddddd"
)

// st is a step of a fixture, with one todo, which is done in a closed step.
type st struct {
	title  string
	block  string
	closed bool
}

// planDoc is a plan with the title "Plan <id>", the front matter keys and the
// steps, and a record that closes the closed ones and then holds the rows.
func planDoc(t *testing.T, id, keys string, steps []st, rows ...plan.Row) string {
	t.Helper()
	body := "---\nratchet: 1\nplan: " + id + "\nrepos: [api]\n" + keys + "---\n# Plan " + id + "\n\n"
	for _, s := range steps {
		mark := " "
		if s.closed {
			mark = "x"
		}
		body += section(s.title, s.block, mark)
	}
	var all []plan.Row
	for _, s := range steps {
		if s.closed {
			all = append(all, closeRow(idsOf(t, body)[s.title], 1, nil))
		}
	}
	all = append(all, rows...)
	if len(all) == 0 {
		return body
	}
	return appendRows(t, body, all...)
}

// set computes the status of the contents, at the paths 0.md, 1.md and so on.
func set(contents ...string) []status.Entry {
	var files []status.File
	for i, content := range contents {
		files = append(files, status.File{Path: fmt.Sprintf("%d.md", i), Content: []byte(content)})
	}
	return status.Set(files)
}

// lineOf is the number of the nth line, from 1, that holds the text.
func lineOf(t *testing.T, content, text string, nth int) int {
	t.Helper()
	for i, line := range strings.Split(content, "\n") {
		if strings.Contains(line, text) {
			if nth--; nth == 0 {
				return i + 1
			}
		}
	}
	t.Fatalf("no line with %q in\n%s", text, content)
	return 0
}

// found lists a plan's findings, each as line:code.
func found(findings []plan.Finding) []string {
	var out []string
	for _, f := range findings {
		out = append(out, fmt.Sprintf("%d:%s", f.Line, f.Code))
	}
	return out
}

// waits describes the dependencies of a plan, each as its ID, state, counts,
// title, reason and path.
func waits(e status.Entry) []string {
	var out []string
	for _, d := range e.Dependencies {
		out = append(out, fmt.Sprintf("%s %s %d/%d %q %q %s", d.ID, d.State, d.Closed, d.BeforeLanding, d.Title, d.Reason, d.Path))
	}
	return out
}

const after = "after_landing: true"

// findingPrefix starts the reason of a dependency on a plan with a finding
// about its own steps.
const findingPrefix = "the plan has a finding: "

func TestADependencyIsMetOnceTheWorkBeforeLandingIsDone(t *testing.T) {
	t.Parallel()
	// A dependency with two of three steps closed and then three, one whose open
	// step is after-landing, one with no step, and one whose only step is
	// after-landing, open and closed.
	testutil.Covers(t, "ORD-9/3")
	testutil.Covers(t, "ORD-9/5")
	testutil.Covers(t, "ORD-9/6")

	park := plan.Row{At: stamp(8), Event: plan.EventPark, By: plan.RoleUser, Reason: "set aside"}
	later := plan.Row{At: stamp(9), Event: plan.EventPark, By: plan.RoleUser, Reason: "dropped"}
	unpark := plan.Row{At: stamp(10), Event: plan.EventUnpark, By: plan.RoleUser}
	for _, c := range []struct {
		name   string
		steps  []st
		rows   []plan.Row
		state  status.DependencyState
		counts string
		reason string
		ready  bool
	}{
		{
			name: "two of three",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: true,
			}, {
				title:  "Two",
				block:  "",
				closed: true,
			}, {
				title:  "Three",
				block:  "",
				closed: false,
			}},
			state:  status.DependencyStateWaiting,
			counts: "2/3",
		},
		{
			name: "all three",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: true,
			}, {
				title:  "Two",
				block:  "",
				closed: true,
			}, {
				title:  "Three",
				block:  "",
				closed: true,
			}},
			state:  status.DependencyStateMet,
			counts: "3/3",
			ready:  true,
		},
		{
			name: "an after-landing step open",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: true,
			}, {
				title:  "Two",
				block:  after,
				closed: false,
			}},
			state:  status.DependencyStateMet,
			counts: "1/1",
			ready:  true,
		},
		{
			name: "a step open above the after-landing one",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: false,
			}, {
				title:  "Two",
				block:  after,
				closed: true,
			}},
			state:  status.DependencyStateWaiting,
			counts: "0/1",
		},
		{
			name:   "no step",
			state:  status.DependencyStateWaiting,
			counts: "0/0",
		},
		// STA-6 calls it ready to land, as no step is above the first
		// after-landing one, and ORD-9 does not count it as met.
		{
			name: "only an after-landing step, open",
			steps: []st{{
				title:  "One",
				block:  after,
				closed: false,
			}},
			state:  status.DependencyStateWaiting,
			counts: "0/0",
			ready:  true,
		},
		{
			name: "only an after-landing step, closed",
			steps: []st{{
				title:  "One",
				block:  after,
				closed: true,
			}},
			state:  status.DependencyStateMet,
			counts: "0/0",
			ready:  true,
		},
		{
			name: "parked",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: true,
			}},
			rows:   []plan.Row{park, unpark, park, later},
			state:  status.DependencyStateParked,
			counts: "1/1",
			reason: "dropped",
			ready:  true,
		},
		{
			name: "unparked",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: true,
			}},
			rows:   []plan.Row{park, unpark},
			state:  status.DependencyStateMet,
			counts: "1/1",
			ready:  true,
		},
		{
			name: "an unreadable block in a closed step",
			steps: []st{{
				title:  "One",
				block:  "gates: 7",
				closed: true,
			}},
			state:  status.DependencyStateWaiting,
			counts: "1/1",
			reason: findingPrefix + "unreadable-block at line 11",
		},
		{
			name: "an unreadable block above an after-landing step",
			steps: []st{{
				title:  "One",
				block:  "gates: 7",
				closed: true,
			}, {
				title:  "Two",
				block:  after,
				closed: false,
			}},
			state:  status.DependencyStateWaiting,
			counts: "1/1",
			reason: findingPrefix + "unreadable-block at line 11",
		},
		{
			name: "an unreadable block below an after-landing step",
			steps: []st{{
				title:  "One",
				block:  "",
				closed: true,
			}, {
				title:  "Two",
				block:  after,
				closed: false,
			}, {
				title:  "Three",
				block:  "gates: 7",
				closed: false,
			}},
			state:  status.DependencyStateWaiting,
			counts: "1/1",
			reason: findingPrefix + "unreadable-block at line 23",
		},
	} {
		entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), planDoc(t, idB, "", c.steps, c.rows...))
		want := []string{fmt.Sprintf("%s %s %s %q %q 1.md", idB, c.state, c.counts, "Plan "+idB, c.reason)}
		if got := waits(entries[0]); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
		if entries[1].ReadyToLand != c.ready {
			t.Errorf("%s: ready to land is %v", c.name, entries[1].ReadyToLand)
		}
		if waiting := len(entries[0].Waiting()); (waiting == 0) != (c.state == status.DependencyStateMet) {
			t.Errorf("%s: waiting on %d", c.name, waiting)
		}
	}
}

func TestEveryStepBeforeLandingIsClosed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-6/1")

	got := set(planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}, {
		title:  "Two",
		block:  "",
		closed: true,
	}, {
		title:  "Three",
		block:  after,
		closed: false,
	}}))[0]
	if !got.ReadyToLand || got.Closed != 2 || got.BeforeLanding != 2 {
		t.Errorf("ready %v, %d of %d", got.ReadyToLand, got.Closed, got.BeforeLanding)
	}
}

func TestAFindingAboutAPlansOwnStepsKeepsItFromMeetingADependency(t *testing.T) {
	t.Parallel()

	closed := []st{{
		title:  "One",
		block:  "",
		closed: true,
	}}
	done := planDoc(t, idB, "", closed)
	recordSuffix := done[strings.Index(done, "## Record"):]
	bodyPrefix := strings.TrimSuffix(done, recordSuffix)
	// The close of One, and nothing but what each case adds.
	for _, c := range []struct {
		name string
		add  string
		code api.FindingCode
		at   string
	}{
		{
			name: "a todo with no space in its box",
			add:  "## Two\n\n- [ ] a\n- [] x\n\n",
			code: "unknown-mark",
			at:   "- [] x",
		},
		{
			name: "a second step of only such a todo",
			add:  "## Two\n\n- [] x\n\n",
			code: "unknown-mark",
			at:   "- [] x",
		},
		{
			name: "a block in a section with no todo yet",
			add:  "## Two\n\n```ratchet\ngates: [make]\n```\n\n",
			code: "block-outside-step",
			at:   "```ratchet",
		},
		{
			name: "an unmarked step after an after-landing one",
			add:  section("Two", after, " ") + section("Three", "", " "),
			code: "after-landing-order",
			at:   "## Three",
		},
		{
			name: "a skipped todo with no row",
			add:  section("Two", after, "-"),
			code: "skip-missing",
			at:   "[-] Two 1",
		},
	} {
		doc := bodyPrefix + c.add + recordSuffix
		entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), doc)
		on, d := entries[1], entries[0].Dependencies[0]
		want := fmt.Sprintf("%s%s at line %d", findingPrefix, c.code, lineOf(t, doc, c.at, 1))
		if on.ReadyToLand || d.State != status.DependencyStateWaiting || d.Reason != want {
			t.Errorf("%s: ready %v, %s, %q, want %q", c.name, on.ReadyToLand, d.State, d.Reason, want)
		}
	}
}

// A plan that may be missing a step or a todo from its counts is not finished.
func TestAPlanThatMayHideWorkIsNotFinished(t *testing.T) {
	t.Parallel()

	done := planDoc(t, idB, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}})
	recordSuffix := done[strings.Index(done, "## Record"):]
	bodyPrefix := strings.TrimSuffix(done, recordSuffix)
	for _, c := range []struct {
		name string
		add  string
		work status.Work
		met  bool
	}{
		{
			name: "nothing",
			add:  "",
			work: status.WorkFinished,
			met:  true,
		},
		{
			name: "an unknown mark",
			add:  "## Two\n\n- [] x\n\n",
			work: status.WorkStarted,
			met:  false,
		},
		{
			name: "a block outside a step",
			add:  "## Two\n\n```ratchet\ngates: [make]\n```\n\n",
			work: status.WorkStarted,
			met:  false,
		},
		// A fence closed too late takes in the todos above its closing line.
		{
			name: "a block that cannot be read",
			add:  "## Two\n\n- [ ] a\n\n```ratchet\n- [ ] b\n```\n\n",
			work: status.WorkStarted,
			met:  false,
		},
	} {
		entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), bodyPrefix+c.add+recordSuffix)
		on := entries[1]
		word, _ := shown(on, false)
		met := entries[0].Dependencies[0].State == status.DependencyStateMet
		if on.Work != c.work || met != c.met || on.ReadyToLand != c.met {
			t.Errorf("%s: %s, shown as %s, met %v, ready %v", c.name, on.Work, word, met, on.ReadyToLand)
		}
	}

	// A plan that was never started stays not started.
	fresh := set(frontPrefix + "## One\n\n- [ ] a\n\n## Two\n\n- [] x\n")[0]
	if fresh.Work != status.WorkNotStarted || len(fresh.Findings) == 0 {
		t.Errorf("%s, %v", fresh.Work, fresh.Findings)
	}

	// With a step block that cannot be read and every step closed, the word is
	// working.
	unreadable := planDoc(t, idB, "", []st{{
		title:  "One",
		block:  "gates: 7",
		closed: true,
	}})
	got := set(unreadable)[0]
	if word, _ := shown(got, false); word != "working" || got.ReadyToLand {
		t.Errorf("shown as %s, ready %v", word, got.ReadyToLand)
	}
}

// Steps out of after-landing order hold nothing back once all of them are
// closed.
func TestStepsOutOfOrderThatAreAllClosed(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		closed bool
		work   status.Work
		state  status.DependencyState
	}{{
		closed: true,
		work:   status.WorkFinished,
		state:  status.DependencyStateMet,
	}, {
		closed: false,
		work:   status.WorkStarted,
		state:  status.DependencyStateWaiting,
	}} {
		steps := []st{{
			title:  "One",
			block:  "",
			closed: true,
		}, {
			title:  "Two",
			block:  after,
			closed: true,
		}, {
			title:  "Three",
			block:  "",
			closed: c.closed,
		}}
		entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), planDoc(t, idB, "", steps))
		on, d := entries[1], entries[0].Dependencies[0]
		if on.Work != c.work || d.State != c.state || on.ReadyToLand != c.closed || len(on.Findings) != 1 {
			t.Errorf("closed %v: %s, %s, ready %v, %v", c.closed, on.Work, d.State, on.ReadyToLand, on.Findings)
		}
	}
}

// A finding that leaves the steps and todos reliable changes nothing here.
func TestOtherFindingsLeaveADependencyMet(t *testing.T) {
	t.Parallel()

	closed := []st{{
		title:  "One",
		block:  "",
		closed: true,
	}}
	for _, doc := range []string{
		planDoc(t, idB, "depends_on: ["+idD+", "+idB+"]\n", closed),
		strings.Replace(planDoc(t, idB, "", closed), "## Record", "## Decisions\n\n- [ ] a\n\n## Record", 1),
	} {
		entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), doc)
		if got := entries[0].Dependencies[0].State; got != status.DependencyStateMet || len(entries[1].Findings) == 0 {
			t.Errorf("%s with %v", got, entries[1].Findings)
		}
	}
}

// The first of two findings is the one the reason names.
func TestTheReasonNamesTheFirstFinding(t *testing.T) {
	t.Parallel()

	doc := "---\nratchet: 1\nplan: " + idB + "\nrepos: [api]\n---\n\n" + section("One", "", "-") + "## Two\n\n- [] x\n"
	entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), doc)
	want := fmt.Sprintf("%sskip-missing at line %d", findingPrefix, lineOf(t, doc, "[-]", 1))
	if got := entries[0].Dependencies[0].Reason; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// ReadyFindings and Waiting each leave the full list as it was. An entry that
// they drop comes before one that they keep, which a filter in place would
// overwrite.
func TestFilteringKeepsTheFullLists(t *testing.T) {
	t.Parallel()

	a := planDoc(t, idA, dependsOn(idB, idC), nil) + "## Decisions\n\n- [ ] no\n\n## Two\n\n- [?] x\n"
	e := set(a, planDoc(t, idB, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}}), planDoc(t, idC, "", nil))[0]
	findings, deps := found(e.Findings), waits(e)
	if len(findings) != 2 || len(e.ReadyFindings()) != 1 || len(deps) != 2 || len(e.Waiting()) != 1 {
		t.Fatalf("%v and %q", findings, deps)
	}
	if got := found(e.Findings); !slices.Equal(got, findings) {
		t.Errorf("findings %v, want %v", got, findings)
	}
	if got := waits(e); !slices.Equal(got, deps) {
		t.Errorf("dependencies %q, want %q", got, deps)
	}
}

// A block above the first step may be meant for any step, so none of them is
// known not to be after-landing.
func TestABlockAboveTheFirstStepIsNotReadyToLand(t *testing.T) {
	t.Parallel()
	doc := planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}})
	doc = strings.Replace(doc, "## One", "```ratchet\n"+after+"\n```\n\n## One", 1)
	if got := set(doc)[0]; got.Err != nil || got.ReadyToLand {
		t.Errorf("error %v, ready %v", got.Err, got.ReadyToLand)
	}
}

func TestAnEntryThatNamesNoOnePlan(t *testing.T) {
	t.Parallel()
	closed := []st{{
		title:  "One",
		block:  "",
		closed: true,
	}}
	unreadable := planDoc(t, idC, "", closed) + "after the record\n"
	entries := set(
		planDoc(t, idA, "depends_on:\n  - "+idD+"\n  - "+idB+"\n  - "+idC+"\n  - "+idD+"\n  - later\n", nil),
		planDoc(t, idB, "", closed),
		planDoc(t, idB, "", closed),
		unreadable,
		"# Not a plan\n",
	)
	// The entry that is not a plan ID makes its own plan unreadable, and it has
	// dependencies all the same.
	want := []string{
		idD + ` unresolved 0/0 "" "" `,
		idB + ` unresolved 0/0 "" "more than one file has this plan ID" `,
		idC + ` waiting 0/0 "Plan ` + idC + `" "the plan cannot be read" 3.md`,
		`later unresolved 0/0 "" "" `,
	}
	if got := waits(entries[0]); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if len(entries) != 4 {
		t.Fatalf("%d entries", len(entries))
	}
	if e := entries[3]; e.Err == nil || e.Report != nil || e.Approval != status.ApprovalUnknown || e.Work != 0 || e.ReadyToLand {
		t.Errorf("an unreadable plan has a status: %+v", e)
	}
}

// A plan that names itself waits for good, with its work done or not.
func TestAPlanThatNamesItself(t *testing.T) {
	t.Parallel()

	for _, closed := range []bool{false, true} {
		got := set(planDoc(t, idA, "depends_on: ["+idA+"]\n", []st{{
			title:  "One",
			block:  "",
			closed: closed,
		}}))[0]
		if d := got.Dependencies[0]; d.State != status.DependencyStateWaiting || d.Reason != "a plan's dependency on itself is never met" {
			t.Errorf("closed %v: %s, %q", closed, d.State, d.Reason)
		}
	}
	// A step started ahead of the plan itself keeps its marker.
	doc := planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}})
	id := idsOf(t, strings.SplitAfter(doc, "## Record")[0])["One"]
	got := set(appendRows(t, doc, ahead(id, 2, nil, []string{idA})), planDoc(t, idB, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}}))[0]
	if n := len(got.Report.Steps[0].Ahead); n != 1 {
		t.Errorf("%d rows", n)
	}
}

func TestChangingDependsOnVoidsAnApprovalAndPriorityAndGroupDoNot(t *testing.T) {
	t.Parallel()
	// Editing depends_on, and editing priority or group, on a ready plan.
	testutil.Covers(t, "ORD-13/1")
	testutil.Covers(t, "ORD-13/2")

	keys := "depends_on: [" + idB + "]\npriority: P2\ngroup: billing\n"
	approved := approve(t, planDoc(t, idA, keys, []st{{
		title:  "One",
		block:  "",
		closed: false,
	}}))
	for _, c := range []struct {
		old      string
		new      string
		approval status.Approval
		flags    []string
	}{
		{
			old:      "",
			new:      "",
			approval: status.ApprovalReady,
			flags:    nil,
		},
		{
			old:      idB,
			new:      idC,
			approval: status.ApprovalChangedSinceReady,
			flags:    []string{"changed since approval"},
		},
		{
			old:      "depends_on: [" + idB + "]\n",
			new:      "",
			approval: status.ApprovalChangedSinceReady,
			flags:    []string{"changed since approval"},
		},
		{
			old:      "priority: P2",
			new:      "priority: P0",
			approval: status.ApprovalReady,
			flags:    nil,
		},
		{
			old:      "priority: P2\n",
			new:      "",
			approval: status.ApprovalReady,
			flags:    nil,
		},
		{
			old:      "group: billing",
			new:      "group: search",
			approval: status.ApprovalReady,
			flags:    nil,
		},
		{
			old:      "group: billing\n",
			new:      "",
			approval: status.ApprovalReady,
			flags:    nil,
		},
	} {
		entries := set(
			strings.Replace(approved, c.old, c.new, 1),
			planDoc(t, idB, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}}),
			planDoc(t, idC, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}}),
		)
		_, flags := shown(entries[0], false)
		if entries[0].Approval != c.approval || !slices.Equal(flags, c.flags) {
			t.Errorf("%q for %q: %s, flags %q", c.new, c.old, entries[0].Approval, flags)
		}
	}
}

func TestContentHasTheStatusOfTheFileWithNoFileRead(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-2/5")

	content := []byte(approve(t, planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}, {
		title:  "Two",
		block:  "",
		closed: false,
	}})))
	dir := t.TempDir()
	file := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(file, content, 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	fromFile := status.Set([]status.File{{
		Path:    file,
		Content: read,
	}})
	// The file now says otherwise, and no file has the second path.
	if err := os.WriteFile(file, []byte(planDoc(t, idB, "", nil)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(dir, "none", "plan.md")} {
		got := status.Set([]status.File{{
			Path:    path,
			Content: content,
		}})
		want := slices.Clone(fromFile)
		want[0].Path = path
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", path, got[0], want[0])
		}
		if got[0].Approval != status.ApprovalReady || got[0].Work != status.WorkStarted || got[0].Closed != 1 {
			t.Errorf("%s: %s, %s, %d closed", path, got[0].Approval, got[0].Work, got[0].Closed)
		}
	}
}

func dependsOn(ids ...string) string {
	return "depends_on:\n  - " + strings.Join(ids, "\n  - ") + "\n"
}

// A plan that has an error of its own keeps it when its ID is in two files.
func TestADuplicatedPlanKeepsItsOwnError(t *testing.T) {
	t.Parallel()

	doc := planDoc(t, idA, "", nil)
	for _, e := range set(doc, strings.Replace(doc, "repos: [api]", "repos: [api", 1)) {
		if e.Path == "1.md" && (e.Err == nil || strings.Contains(e.Err.Error(), "same plan ID")) {
			t.Errorf("%v", e.Err)
		}
	}
}

// Front matter that does not parse gives the plan's ID only for finding it,
// from the one line that has it.
func TestAPlanWhoseFrontMatterDoesNotParseIsFoundByItsPlanLine(t *testing.T) {
	t.Parallel()

	broken := func(lines string) string { return "---\nratchet: 1\n" + lines + "repos: [api\n---\n" }
	depends := planDoc(t, idA, "depends_on: ["+idB+"]\n", nil)
	for _, c := range []struct {
		name  string
		doc   string
		found bool
	}{
		{
			name:  "a plan line",
			doc:   broken("plan: " + idB + "\n"),
			found: true,
		},
		{
			name:  "and a nested one",
			doc:   broken("plan: " + idB + "\nx:\n  plan: " + idC + "\n"),
			found: true,
		},
		{
			name:  "with a comment",
			doc:   broken("plan: " + idB + "  # copied\n"),
			found: true,
		},
		{
			name:  "a line after the mistake",
			doc:   "---\nratchet: 1\nrepos: [api\nplan: " + idB + "\n---\n",
			found: true,
		},
		{
			name:  "not closed",
			doc:   "---\nratchet: 1\nplan: " + idB + "\n\n## S\n",
			found: true,
		},
		{
			name:  "no plan line",
			doc:   broken(""),
			found: false,
		},
		{
			name:  "two plan lines",
			doc:   broken("plan: " + idB + "\nplan: " + idC + "\n"),
			found: false,
		},
		{
			name:  "a nested line",
			doc:   broken("x:\n  plan: " + idB + "\n"),
			found: false,
		},
		{
			name:  "not an ID",
			doc:   broken("plan: " + idB + "x\n"),
			found: false,
		},
		{
			name:  "text after the ID",
			doc:   broken("plan: " + idB + " x\n"),
			found: false,
		},
	} {
		entries := set(depends, c.doc)
		d, findings := entries[0].Dependencies[0], found(entries[0].Findings)
		wantState, wantFindings := status.DependencyStateUnresolved, []string{"5:dependency-unknown"}
		if c.found {
			wantState, wantFindings = status.DependencyStateWaiting, nil
		}
		if d.State != wantState || !slices.Equal(findings, wantFindings) {
			t.Errorf("%s: %s, %q, %v", c.name, d.State, d.Reason, findings)
		}
	}
	// A copy of it is noticed.
	for _, e := range set(planDoc(t, idB, "", nil), broken("plan: "+idB+"\n")) {
		if !slices.ContainsFunc(e.Findings, func(f plan.Finding) bool { return f.Code == "duplicate-plan-id" }) {
			t.Errorf("%s: %v", e.Path, e.Findings)
		}
	}
}

func TestBadDependenciesAreFoundAtTheirLines(t *testing.T) {
	t.Parallel()
	// A depends on itself, on a plan that is not there, and twice on B, which
	// leads nowhere.
	a := planDoc(t, idA, dependsOn(idB, idA, idD, idB, idD, idB), nil)
	entries := set(a, planDoc(t, idB, "", nil))
	want := []string{
		fmt.Sprintf("%d:dependency-self", lineOf(t, a, "- "+idA, 1)),
		fmt.Sprintf("%d:dependency-unknown", lineOf(t, a, "- "+idD, 1)),
		fmt.Sprintf("%d:dependency-repeated", lineOf(t, a, "- "+idB, 2)),
		fmt.Sprintf("%d:dependency-repeated", lineOf(t, a, "- "+idD, 2)),
		fmt.Sprintf("%d:dependency-repeated", lineOf(t, a, "- "+idB, 3)),
	}
	if got := found(entries[0].Findings); !slices.Equal(got, want) {
		t.Fatalf("findings %v, want %v", got, want)
	}
	for _, i := range []int{2, 4} {
		if got := entries[0].Findings[i].Message; !strings.HasSuffix(got, fmt.Sprintf("line %d too", lineOf(t, a, "- "+idB, 1))) {
			t.Errorf("the message %q does not say where the first one is", got)
		}
	}
	// An entry that is not a plan ID is an error already, and not unknown too.
	bad := set(planDoc(t, idA, dependsOn("later"), nil))
	if got := found(bad[0].Findings); !slices.Equal(got, []string{"6:unreadable-plan"}) {
		t.Errorf("findings %v", got)
	}
}

// cycles lists each plan's cycle findings as line:letters, where the letters
// are the plans in the order of the message.
func cycles(entries []status.Entry) [][]string {
	out := make([][]string, len(entries))
	for i, e := range entries {
		for _, f := range e.Findings {
			if f.Code != "dependency-cycle" {
				continue
			}
			names := strings.TrimPrefix(f.Message, "a cycle of dependencies: ")
			var letters []string
			for name := range strings.SplitSeq(names, " depends on ") {
				letter := name[len(name)-2 : len(name)-1]
				// Each plan is named by its title and its ID.
				id := "p-" + strings.Repeat(letter, 8)
				if name != fmt.Sprintf("%q (%s)", "Plan "+id, id) {
					letter = name
				}
				letters = append(letters, letter)
			}
			out[i] = append(out[i], fmt.Sprintf("%d:%s", f.Line, strings.Join(letters, "")))
		}
	}
	return out
}

func TestACycleNamesItsPlansInOrder(t *testing.T) {
	t.Parallel()
	// With these keys the first entry is at line 6.
	for _, c := range []struct {
		name string
		deps [][]string
		want [][]string
	}{
		{
			name: "two plans",
			deps: [][]string{{idB}, {idA}},
			want: [][]string{{"6:aba"}, {"6:bab"}},
		},
		{
			name: "three plans",
			deps: [][]string{{idB}, {idC}, {idA}},
			want: [][]string{{"6:abca"}, {"6:bcab"}, {"6:cabc"}},
		},
		// D only leads into the cycle.
		{
			name: "a plan that leads in",
			deps: [][]string{{idB}, {idA}, nil, {idA}},
			want: [][]string{{"6:aba"}, {"6:bab"}, nil, nil},
		},
		{
			name: "two cycles that share a plan",
			deps: [][]string{{idB, idC}, {idA}, {idA}},
			want: [][]string{{"6:aba", "7:aca"}, {"6:bab"}, {"6:cac"}},
		},
		{
			name: "no cycle",
			deps: [][]string{{idB, idC}, {idC}, nil},
			want: [][]string{nil, nil, nil},
		},
		// The shortest way back is named, past the longer one through the
		// entry before it.
		{
			name: "a shortcut",
			deps: [][]string{{idB}, {idC, idA}, {idA}},
			want: [][]string{{"6:aba"}, {"6:bcab", "7:bab"}, {"6:cabc"}},
		},
		{
			name: "a plan that names itself in a cycle",
			deps: [][]string{{idA, idB}, {idA}},
			want: [][]string{{"7:aba"}, {"6:bab"}},
		},
		// The search passes an entry that names no plan.
		{
			name: "a cycle past an unknown plan",
			deps: [][]string{{idB}, {idD, idA}},
			want: [][]string{{"6:aba"}, {"7:bab"}},
		},
		{
			name: "an entry twice",
			deps: [][]string{{idB, idB}, {idA}},
			want: [][]string{{"6:aba"}, {"6:bab"}},
		},
	} {
		var docs []string
		for i, deps := range c.deps {
			keys := ""
			if deps != nil {
				keys = dependsOn(deps...)
			}
			docs = append(docs, planDoc(t, []string{idA, idB, idC, idD}[i], keys, nil))
		}
		if got := cycles(set(docs...)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Which file of two with one ID is meant cannot be known, so no cycle runs
// through either.
func TestNoCycleRunsThroughADuplicatedPlan(t *testing.T) {
	t.Parallel()
	a, b := planDoc(t, idA, dependsOn(idB), nil), planDoc(t, idB, dependsOn(idA), nil)
	for _, entries := range [][]status.Entry{set(a, b, b), set(b, a, a)} {
		for _, e := range entries {
			if slices.ContainsFunc(e.Findings, func(f plan.Finding) bool { return f.Code == "dependency-cycle" }) {
				t.Errorf("%s: %v", e.Path, e.Findings)
			}
		}
	}
}

func TestTwoFilesWithOnePlanID(t *testing.T) {
	t.Parallel()
	doc := planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: false,
	}})
	for _, e := range set(doc, doc) {
		word, _ := e.Show(false)
		if e.Err == nil || e.Report != nil || e.Approval != status.ApprovalUnknown || e.Work != 0 || e.ReadyToLand || word != 0 {
			t.Errorf("%s has a status: %+v", e.Path, e)
		}
		if got := found(e.Findings); !slices.Equal(got, []string{"0:duplicate-plan-id"}) {
			t.Errorf("%s: %v", e.Path, got)
		}
	}
	// A copy that cannot be read is a copy all the same.
	entries := set(doc, planDoc(t, idB, "", nil), doc, appendRows(t, doc, unready())+"after\n")
	want := [][]string{{"2.md, 3.md"}, nil, {"0.md, 3.md"}, {"0.md, 2.md"}}
	for i, e := range entries {
		var got []string
		for _, f := range e.ReadyFindings() {
			if f.Code != "duplicate-plan-id" {
				continue
			}
			if f.Line != 0 {
				t.Errorf("%s: the finding is at line %d", e.Path, f.Line)
			}
			others, rest, _ := strings.Cut(f.Message, " has ")
			if !strings.Contains(rest, idA) || !strings.Contains(rest, "ratchet plan init") {
				t.Errorf("%s: %q", e.Path, f.Message)
			}
			got = append(got, others)
		}
		if !slices.Equal(got, want[i]) {
			t.Errorf("%s: %q, want %q", e.Path, got, want[i])
		}
	}
}

// A plan with no ID is not a copy of another with none.
func TestPlansWithNoIDAreNoDuplicates(t *testing.T) {
	t.Parallel()
	doc := "---\nratchet: 1\nrepos: [api]\n---\n"
	for _, e := range set(doc, doc) {
		if slices.ContainsFunc(e.Findings, func(f plan.Finding) bool { return f.Code == "duplicate-plan-id" }) {
			t.Errorf("findings %v", e.Findings)
		}
	}
}

func TestAGroupOfOnePlanThatIsCloseToAnother(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		groups []string
		// want holds, for each plan, the group its finding names, if any.
		want []string
	}{
		{
			name:   "one letter short",
			groups: []string{"billing", "biling", "billing"},
			want:   []string{"", "billing", ""},
		},
		{
			name:   "case and separators",
			groups: []string{"search-rewrite", "Search Rewrit", "search-rewrite"},
			want:   []string{"", "search-rewrite", ""},
		},
		{
			name:   "two edits",
			groups: []string{"billing", "billing", "bilin"},
			want:   []string{"", "", "billing"},
		},
		{
			name:   "three edits",
			groups: []string{"billing", "billing", "bili"},
			want:   []string{"", "", ""},
		},
		// Two plans in a group are not a mistyped name.
		{
			name:   "used twice",
			groups: []string{"billing", "biling", "biling"},
			want:   []string{"biling", "", ""},
		},
		{
			name:   "no other group",
			groups: []string{"billing", "", ""},
			want:   []string{"", "", ""},
		},
		{
			name:   "the near one is not the first",
			groups: []string{"archive", "billing", "biling"},
			want:   []string{"", "biling", "billing"},
		},
		{
			name:   "both folded",
			groups: []string{"Search-Rewrite", "searchrewrit", "Search-Rewrite"},
			want:   []string{"", "Search-Rewrite", ""},
		},
		{
			name:   "one each",
			groups: []string{"ab", "abc", ""},
			want:   []string{"abc", "ab", ""},
		},
		{
			name:   "a tie",
			groups: []string{"abd", "abc", "abe"},
			want:   []string{"abc", "abd", "abc"},
		},
	} {
		var docs []string
		for i, group := range c.groups {
			keys := ""
			if group != "" {
				keys = "group: " + group + "\n"
			}
			docs = append(docs, planDoc(t, []string{idA, idB, idC}[i], keys, nil))
		}
		for i, e := range set(docs...) {
			var want []string
			if c.want[i] != "" {
				want = []string{"5:group-near-match"}
			}
			got := found(e.Findings)
			if !slices.Equal(got, want) {
				t.Errorf("%s, plan %d: %v, want %v", c.name, i, got, want)
			} else if want != nil && !strings.HasSuffix(e.Findings[0].Message, fmt.Sprintf("close to %q", c.want[i])) {
				t.Errorf("%s, plan %d: %q, want %s", c.name, i, e.Findings[0].Message, c.want[i])
			}
		}
	}
}

func TestTheFindingsOfAPlanThatCanBeRead(t *testing.T) {
	t.Parallel()
	doc := "---\nratchet: 1\nplan: " + idA + "\nrepos: [api]\n---\n\n" +
		section("One", "", "-", "?") + section("Two", after, " ") + section("Three", "", " ") +
		section("Four", "nonsense: 1", " ") + section("Five", "", " ") + section("Six", "", "/", " ", "-", "x") +
		"## Notes\n\n```ratchet\n" + after + "\n```\n\n" +
		"## Decisions\n\n- [ ] no\n\n## Decisions\n\n"
	p, ids := parse(t, doc)
	todos := p.Steps()[5].Todos
	// Six is closed with open todos and a skip that has its row, and the close
	// of Five names a pass that is not there.
	full := appendRows(
		t,
		doc,
		skip(ids["Six"], 1, todos[2].ID),
		closeRow(ids["Five"], 2, []plan.Relied{pass(ids["Five"], 1, "make check")}),
		closeRow(ids["Six"], 3, nil),
		checked(ids["Three"], 4, pass(ids["Three"], 1, "make check")),
	)
	got := set(full)[0]
	at := func(code, text string, nth int) string { return fmt.Sprintf("%d:%s", lineOf(t, full, text, nth), code) }
	want := []string{
		at("skip-missing", "[-] One 1", 1),
		at("unknown-mark", "[?] One 2", 1),
		at("after-landing-order", "## Three", 1),
		at("unreadable-block", "nonsense", 1),
		at("after-landing-order", "## Five", 1),
		at("after-landing-order", "## Six", 1),
		at("open-in-closed-step", "[/] Six 1", 1),
		at("open-in-closed-step", "[ ] Six 2", 1),
		fmt.Sprintf("%d:block-outside-step", lineOf(t, full, "## Notes", 1)+2),
		at("checkbox-in-decisions", "[ ] no", 1),
		at("decisions-repeated", "## Decisions", 2),
		at("close-unbacked", `"event":"close"`, 1),
		at("close-unbacked", `"event":"checked"`, 1),
	}
	if findings := found(got.Findings); !slices.Equal(findings, want) {
		t.Errorf("findings\n%v, want\n%v", findings, want)
	}
	// STA-9 lists what refuses a ready mark.
	blocking := slices.DeleteFunc(slices.Clone(want), func(f string) bool {
		_, code, _ := strings.Cut(f, ":")
		return slices.Contains([]string{"open-in-closed-step", "checkbox-in-decisions", "decisions-repeated", "close-unbacked"}, code)
	})
	if findings := found(got.ReadyFindings()); !slices.Equal(findings, blocking) {
		t.Errorf("ready findings\n%v, want\n%v", findings, blocking)
	}
}

func TestTheFindingsOfAPlanThatCannotBeRead(t *testing.T) {
	t.Parallel()
	doc := "---\nratchet: 1\nplan: " + idA + "\nrepos: [api]\nnonsense: 1\n---\n\n" +
		"```ratchet\n" + after + "\n```\n\n" + section("One", "nonsense: 1", "-", "?") +
		"## Record\n\n```ratchet-record\n{}\n```\n"
	got := set(doc)[0]
	// Nothing is said of the steps' statuses, as it has none.
	want := []string{
		"5:unreadable-plan",
		fmt.Sprintf("%d:block-outside-step", lineOf(t, doc, "```ratchet", 1)),
		fmt.Sprintf("%d:unreadable-block", lineOf(t, doc, "nonsense", 2)),
		fmt.Sprintf("%d:unknown-mark", lineOf(t, doc, "[?]", 1)),
		fmt.Sprintf("%d:bad-row", lineOf(t, doc, "{}", 1)),
	}
	if findings := found(got.Findings); !slices.Equal(findings, want) {
		t.Errorf("findings %v, want %v", findings, want)
	}
	if findings := found(got.ReadyFindings()); !slices.Equal(findings, want) {
		t.Errorf("ready findings %v, want %v", findings, want)
	}
}

// The codes that need other plans refuse a ready mark too, but for a repeated
// entry and a group.
func TestTheSetFindingsThatRefuseAReadyMark(t *testing.T) {
	t.Parallel()
	a := planDoc(t, idA, dependsOn(idA, idB, idD, idB)+"group: biling\n", nil)
	entries := set(a, planDoc(t, idB, dependsOn(idA)+"group: billing\n", nil), planDoc(t, idC, "group: billing\n", nil))
	var got []string
	for _, f := range entries[0].ReadyFindings() {
		got = append(got, string(f.Code))
	}
	slices.Sort(got)
	if want := []string{"dependency-cycle", "dependency-self", "dependency-unknown"}; !slices.Equal(got, want) {
		t.Errorf("ready findings %v, want %v", got, want)
	}
	if len(entries[0].Findings) != 5 {
		t.Errorf("findings %v", entries[0].Findings)
	}
}

// A plan with an open todo in a closed step is not finished, ready to land or
// met. The step stays closed, and the plan can still be marked ready.
func TestAnOpenTodoInAClosedStepKeepsAPlanFromFinishing(t *testing.T) {
	t.Parallel()

	done := planDoc(t, idB, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}})
	// A heading with no space leaves the todo in the step above.
	with := strings.Replace(done, "## Record", "##Two\n\n- [ ] y\n\n## Record", 1)
	entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), with)
	on, d := entries[1], entries[0].Dependencies[0]
	if on.Work != status.WorkStarted || on.ReadyToLand || d.State != status.DependencyStateWaiting || on.Report.Steps[0].State != status.StateClosed {
		t.Errorf("%s, ready %v, %s, step %v", on.Work, on.ReadyToLand, d.State, on.Report.Steps[0].State)
	}
	if !strings.Contains(d.Reason, "open-in-closed-step") || len(on.ReadyFindings()) != 0 {
		t.Errorf("%q, %v", d.Reason, on.ReadyFindings())
	}
}

// Front matter that parses gives its ID by its plan key alone, so a line in a
// quoted value that looks like one is not an ID.
func TestAPlanLineInAQuotedValueIsNotAnID(t *testing.T) {
	t.Parallel()

	quoted := "---\nratchet: 1\nnote: \"x\nplan: " + idB + "\n\"\nrepos: [api]\n---\n"
	entries := set(planDoc(t, idA, "depends_on: ["+idB+"]\n", nil), quoted)
	if id := entries[1].Plan.ScopeID(); id != "" || entries[0].Dependencies[0].State != status.DependencyStateUnresolved {
		t.Errorf("%q, %s, %v", id, entries[0].Dependencies[0].State, entries[1].Err)
	}
	// The same value leaves the line as one once the front matter is broken,
	// which shows that the line is the form that is read.
	broken := strings.Replace(quoted, "repos: [api]", "repos: [api", 1)
	if got := set(broken)[0].Plan.ScopeID(); got != idB {
		t.Errorf("broken: %q", got)
	}
}
