package status_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// shown is the word and the flags of an entry, a flag with a count as "n flag".
func shown(e status.Entry, running bool) (string, []string) {
	word, flags := e.Show(running)
	var out []string
	for _, f := range flags {
		flag := f.Kind.String()
		if f.Count > 0 {
			flag = fmt.Sprintf("%d %s", f.Count, flag)
		}
		out = append(out, flag)
	}
	return word.String(), out
}

// approve appends the ready row of the plan as it is now.
func approve(t *testing.T, content string) string {
	t.Helper()
	got := hashes(t, content)
	return appendRows(t, content, readyRow(got.Contract, got.Text))
}

func readyRow(contract, text string) plan.Row {
	return plan.Row{At: stamp(20), Event: plan.EventReady, By: plan.RoleUser, Contract: contract, Text: text}
}

func unready() plan.Row {
	return plan.Row{At: stamp(21), Event: plan.EventUnready, By: plan.RoleUser}
}

// appendRows adds the rows to the plan's record, which it makes if there is
// none.
func appendRows(t *testing.T, content string, rows ...plan.Row) string {
	t.Helper()
	if !strings.Contains(content, "```ratchet-record\n") {
		content += "## Record\n\n```ratchet-record\n```\n"
	}
	headPrefix, ok := strings.CutSuffix(content, "```\n")
	if !ok {
		t.Fatalf("no record at the end of\n%s", content)
	}
	for _, r := range rows {
		line, err := r.Encode()
		if err != nil {
			t.Fatal(err)
		}
		headPrefix += line + "\n"
	}
	return headPrefix + "```\n"
}

func TestApprovalTakesTheFirstRowOfItsTableThatApplies(t *testing.T) {
	t.Parallel()
	// A plan marked ready and then unready.
	testutil.Covers(t, "STA-6/3")

	doc := planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: false,
	}})
	now := hashes(t, doc)
	const stale = "h1-0000000000000000000000000000000000000000000000000000000000000000"
	current := readyRow(now.Contract, now.Text)
	for _, c := range []struct {
		name string
		rows []plan.Row
		want status.Approval
		word string
	}{
		{
			name: "no row",
			rows: nil,
			want: status.ApprovalDraft,
			word: "draft",
		},
		{
			name: "unready after a ready that no longer matches",
			rows: []plan.Row{readyRow(stale, stale), unready()},
			want: status.ApprovalDraft,
			word: "draft",
		},
		{
			name: "unready after a ready that matches",
			rows: []plan.Row{current, unready()},
			want: status.ApprovalDraft,
			word: "draft",
		},
		{
			name: "neither hash",
			rows: []plan.Row{readyRow(stale, stale)},
			want: status.ApprovalChangedSinceReady,
			word: "draft",
		},
		{
			name: "the text only",
			rows: []plan.Row{readyRow(stale, now.Text)},
			want: status.ApprovalChangedSinceReady,
			word: "draft",
		},
		{
			name: "the contract only",
			rows: []plan.Row{readyRow(now.Contract, stale)},
			want: status.ApprovalEditedSinceReady,
			word: "ready",
		},
		{
			name: "both",
			rows: []plan.Row{current},
			want: status.ApprovalReady,
			word: "ready",
		},
		{
			name: "ready after unready",
			rows: []plan.Row{unready(), current},
			want: status.ApprovalReady,
			word: "ready",
		},
		{
			name: "the later of two",
			rows: []plan.Row{readyRow(stale, stale), current},
			want: status.ApprovalReady,
			word: "ready",
		},
		{
			name: "the later of two, stale",
			rows: []plan.Row{current, readyRow(stale, stale)},
			want: status.ApprovalChangedSinceReady,
			word: "draft",
		},
	} {
		content := doc
		if c.rows != nil {
			content = appendRows(t, doc, c.rows...)
		}
		got := set(content)[0]
		if word, _ := shown(got, false); got.Approval != c.want || word != c.word {
			t.Errorf("%s: %s, shown as %s", c.name, got.Approval, word)
		}
	}
}

func TestWorkTakesTheFirstRowOfItsTableThatApplies(t *testing.T) {
	t.Parallel()
	park := plan.Row{At: stamp(8), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}
	unpark := plan.Row{At: stamp(9), Event: plan.EventUnpark, By: plan.RoleUser}
	closed, open := []st{{
		title:  "One",
		block:  "",
		closed: true,
	}}, []st{{
		title:  "One",
		block:  "",
		closed: false,
	}}
	idOf := idsOf(t, planDoc(t, idA, "", open))["One"]
	marked := func(mark string) string {
		return strings.Replace(planDoc(t, idA, "", open), "[ ]", "["+mark+"]", 1)
	}
	for _, c := range []struct {
		name string
		doc  string
		want status.Work
		word string
	}{
		{
			name: "parked, and finished",
			doc:  planDoc(t, idA, "", closed, park),
			want: status.WorkParked,
			word: "parked",
		},
		{
			name: "parked again",
			doc:  planDoc(t, idA, "", closed, park, unpark, park),
			want: status.WorkParked,
			word: "parked",
		},
		{
			name: "unparked, and finished",
			doc:  planDoc(t, idA, "", closed, park, unpark),
			want: status.WorkFinished,
			word: "finished",
		},
		{
			name: "one step of two closed",
			doc: planDoc(t, idA, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}, {
				title:  "Two",
				block:  "",
				closed: false,
			}}),
			want: status.WorkStarted,
			word: "working",
		},
		{
			name: "a todo in progress",
			doc:  marked("/"),
			want: status.WorkStarted,
			word: "working",
		},
		{
			name: "a todo done",
			doc:  marked("x"),
			want: status.WorkStarted,
			word: "working",
		},
		{
			name: "a todo skipped",
			doc:  marked("-"),
			want: status.WorkStarted,
			word: "working",
		},
		{
			name: "a row of a step",
			doc:  planDoc(t, idA, "", open, blockRow(idOf, 2, "why")),
			want: status.WorkStarted,
			word: "working",
		},
		{
			name: "a row of a step that is gone",
			doc:  planDoc(t, idA, "", open, blockRow("s-000000", 2, "why")),
			want: status.WorkStarted,
			word: "working",
		},
		{
			name: "rows of the plan alone",
			doc:  planDoc(t, idA, "", open, park, unpark, unready()),
			want: status.WorkNotStarted,
			word: "draft",
		},
		{
			name: "nothing",
			doc:  planDoc(t, idA, "", open),
			want: status.WorkNotStarted,
			word: "draft",
		},
		// A plan with no step is never finished.
		{
			name: "no step",
			doc:  planDoc(t, idA, "", nil),
			want: status.WorkNotStarted,
			word: "draft",
		},
		{
			name: "no step, and a row of one",
			doc:  planDoc(t, idA, "", nil, blockRow("s-000000", 2, "why")),
			want: status.WorkStarted,
			word: "working",
		},
	} {
		got := set(c.doc)[0]
		word, _ := shown(got, false)
		if got.Work != c.want || word != c.word {
			t.Errorf("%s: %s, shown as %s", c.name, got.Work, word)
		}
		if parked := c.want == status.WorkParked; (got.Parked != nil) != parked {
			t.Errorf("%s: park row %v", c.name, got.Parked)
		}
	}
}

func TestTheWordsAndFlagsOfAPlan(t *testing.T) {
	t.Parallel()
	// Prose edited after ready; a started plan with no ready row; two steps
	// closed and an after-landing one open.
	testutil.Covers(t, "STA-6/1")
	testutil.Covers(t, "STA-6/4")
	testutil.Covers(t, "STA-6/5")

	open := []st{{
		title:  "One",
		block:  "",
		closed: false,
	}}
	started := []st{{
		title:  "One",
		block:  "",
		closed: true,
	}, {
		title:  "Two",
		block:  "",
		closed: false,
	}}
	landing := []st{{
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
	}}
	// The prose is in step One, before its todo.
	prose := func(content string) string {
		return strings.Replace(content, "## One\n\n", "## One\n\nSome prose.\n\n", 1)
	}
	gated := func(content string) string {
		return strings.Replace(content, "- [", "```ratchet\ngates: [make]\n```\n\n- [", 1)
	}
	park := plan.Row{At: stamp(8), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}
	for _, c := range []struct {
		name  string
		doc   string
		word  string
		flags []string
	}{
		{
			name:  "ready",
			doc:   approve(t, planDoc(t, idA, "", open)),
			word:  "ready",
			flags: nil,
		},
		{
			name:  "ready, then edited in prose",
			doc:   prose(approve(t, planDoc(t, idA, "", open))),
			word:  "ready",
			flags: []string{"edited since approval"},
		},
		{
			name:  "ready, then given a gate",
			doc:   gated(approve(t, planDoc(t, idA, "", open))),
			word:  "draft",
			flags: []string{"changed since approval"},
		},
		{
			name:  "not started",
			doc:   planDoc(t, idA, "", open),
			word:  "draft",
			flags: nil,
		},
		{
			name:  "started with no ready row",
			doc:   planDoc(t, idA, "", started),
			word:  "working",
			flags: []string{"never approved"},
		},
		{
			name: "started and changed",
			doc: gated(approve(t, planDoc(t, idA, "", []st{{
				title:  "One",
				block:  "",
				closed: false,
			}, {
				title:  "Two",
				block:  "",
				closed: true,
			}}))),
			word:  "working",
			flags: []string{"changed since approval"},
		},
		{
			name:  "ready to land",
			doc:   approve(t, planDoc(t, idA, "", landing)),
			word:  "working",
			flags: []string{"ready to land"},
		},
		{
			name:  "ready to land, never approved",
			doc:   planDoc(t, idA, "", landing),
			word:  "working",
			flags: []string{"never approved", "ready to land"},
		},
		{
			name: "no after-landing step",
			doc: approve(t, planDoc(t, idA, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}})),
			word:  "finished",
			flags: nil,
		},
		{
			name: "finished with an after-landing step",
			doc: approve(t, planDoc(t, idA, "", []st{{
				title:  "One",
				block:  after,
				closed: true,
			}})),
			word:  "finished",
			flags: nil,
		},
		{
			name:  "parked, ready to land",
			doc:   approve(t, planDoc(t, idA, "", landing, park)),
			word:  "parked",
			flags: nil,
		},
		{
			name: "not started, ready to land",
			doc: approve(t, planDoc(t, idA, "", []st{{
				title:  "One",
				block:  after,
				closed: false,
			}})),
			word:  "ready",
			flags: nil,
		},
		{
			name: "finished and never approved",
			doc: planDoc(t, idA, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}}),
			word:  "finished",
			flags: nil,
		},
		{
			name: "finished and edited",
			doc: prose(approve(t, planDoc(t, idA, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}}))),
			word:  "finished",
			flags: []string{"edited since approval"},
		},
	} {
		word, flags := shown(set(c.doc)[0], false)
		if word != c.word || !slices.Equal(flags, c.flags) {
			t.Errorf("%s: %s %q, want %s %q", c.name, word, flags, c.word, c.flags)
		}
	}
}

func TestAWaitingPlanShowsWhatItWaitsOn(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-6/6")

	doc := planDoc(t, idA, "depends_on: ["+idB+"]\n", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}, {
		title:  "Two",
		block:  "",
		closed: false,
	}})
	on := planDoc(t, idB, "", []st{{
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
	}})
	got := set(approve(t, doc), on)[0]
	word, flags := shown(got, false)
	if word != "working" || !slices.Equal(flags, []string{"waiting on"}) {
		t.Errorf("%s %q", word, flags)
	}
	waiting := got.Waiting()
	if len(waiting) != 1 || waiting[0].Title != "Plan "+idB || waiting[0].Closed != 2 || waiting[0].BeforeLanding != 3 {
		t.Errorf("waiting on %+v", waiting)
	}
}

// Every flag that can show at once is in the order of STA-6's table, with the
// count of each kind that has one.
func TestTheOrderOfTheFlags(t *testing.T) {
	t.Parallel()
	steps := []st{{
		title:  "One",
		block:  "",
		closed: true,
	}, {
		title:  "Two",
		block:  "",
		closed: false,
	}, {
		title:  "Three",
		block:  "",
		closed: false,
	}, {
		title:  "Four",
		block:  after,
		closed: false,
	}}
	doc := planDoc(t, idA, "depends_on: ["+idB+"]\n", steps)
	ids := idsOf(t, strings.SplitAfter(doc, "## Record")[0])
	full := appendRows(
		t,
		doc,
		blockRow(ids["Two"], 2, "a"),
		blockRow(ids["Three"], 3, "b"),
		ahead(ids["Two"], 4, []string{"s-000000"}, nil),
		ahead(ids["Two"], 5, []string{"s-000000"}, nil),
		ahead(ids["Three"], 6, []string{"s-000000"}, nil),
		ahead(ids["Four"], 7, []string{ids["One"]}, nil),
		blockRow("s-000001", 8, "c"),
		blockRow("s-000002", 9, "d"),
		blockRow("s-000002", 10, "e"),
	)
	got := set(full)[0]
	word, flags := shown(got, true)
	want := []string{"never approved", "waiting on", "2 blocked", "2 started ahead", "2 detached", "run in progress"}
	if word != "working" || !slices.Equal(flags, want) {
		t.Errorf("%s %q, want %q", word, flags, want)
	}
	if _, without := shown(got, false); !slices.Equal(without, want[:5]) {
		t.Errorf("with no run, %q", without)
	}
}

// An approval that nobody computed is neither draft nor ready.
func TestTheZeroApproval(t *testing.T) {
	t.Parallel()

	var zero status.Entry
	if zero.Approval == status.ApprovalDraft || zero.Approval == status.ApprovalReady || zero.Approval.String() != "unknown" {
		t.Errorf("%s", zero.Approval)
	}
}

func TestAPlanWithAnErrorHasNoWord(t *testing.T) {
	t.Parallel()
	got := set(planDoc(t, idA, "nonsense: 1\n", nil))[0]
	if word, flags := got.Show(true); word != 0 || flags != nil {
		t.Errorf("%d %v", word, flags)
	}
}

func TestAStepStartedAheadOfAPlanThatIsNotMet(t *testing.T) {
	t.Parallel()
	doc := planDoc(t, idA, "", []st{{
		title:  "One",
		block:  "",
		closed: false,
	}})
	id := idsOf(t, doc)["One"]
	doc = appendRows(t, doc, ahead(id, 2, nil, []string{idB}))
	closed := planDoc(t, idB, "", []st{{
		title:  "One",
		block:  "",
		closed: true,
	}})
	for _, c := range []struct {
		name  string
		on    []string
		ahead int
	}{
		{
			name:  "not there",
			on:    nil,
			ahead: 1,
		},
		{
			name: "open",
			on: []string{planDoc(t, idB, "", []st{{
				title:  "One",
				block:  "",
				closed: false,
			}})},
			ahead: 1,
		},
		{
			name: "met",
			on: []string{planDoc(t, idB, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}, {
				title:  "Two",
				block:  after,
				closed: false,
			}})},
			ahead: 0,
		},
		// Each of these two is ready to land and meets no dependency.
		{
			name: "only an after-landing step, open",
			on: []string{planDoc(t, idB, "", []st{{
				title:  "One",
				block:  after,
				closed: false,
			}})},
			ahead: 1,
		},
		{
			name: "parked",
			on: []string{planDoc(t, idB, "", []st{{
				title:  "One",
				block:  "",
				closed: true,
			}}, plan.Row{At: stamp(8), Event: plan.EventPark, By: plan.RoleUser, Reason: "later"})},
			ahead: 1,
		},
		{
			name:  "two files",
			on:    []string{closed, closed},
			ahead: 1,
		},
	} {
		got := set(append([]string{doc}, c.on...)...)[0]
		if n := len(got.Report.Steps[0].Ahead); n != c.ahead {
			t.Errorf("%s: %d rows", c.name, n)
		}
	}
}
