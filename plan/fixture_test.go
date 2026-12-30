package plan_test

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// stamp is the time of the fixtures' rows, at a second of its own.
func stamp(second int) time.Time {
	return time.Date(2026, 12, 21, 9, 14, second, 0, time.UTC)
}

// Each line is written from the tables of STA-1 and STA-2, with another value in
// every field, so that a field read into another one shows. A writer and a
// reader that share a wrong table agree with each other, and not with these.
func TestARowOfEachEvent(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-2/1")

	api, web := "a1", "w2"
	exit := 3
	relied := []plan.Relied{{
		Run:    "make",
		Repo:   "api",
		Dir:    "sub",
		Step:   "s-9",
		At:     stamp(50),
		Reused: true,
	}}
	const reliedText = `[{"run":"make","repo":"api","dir":"sub","step":"s-9","at":"2026-12-21T09:14:50Z","reused":true}]`
	tests := []struct {
		line string
		want plan.Row
	}{
		{
			line: `{"at":"2026-12-21T09:14:01Z","event":"ready","by":"user","via":"boss","contract":"h1-c","text":"h1-t"}`,
			want: plan.Row{At: stamp(1), Event: "ready", By: "user", Via: "boss", Contract: "h1-c", Text: "h1-t"},
		},
		{
			line: `{"at":"2026-12-21T09:14:02Z","event":"start","by":"ratchet","step":"s-1","title":"T","trees":{"api":"a1","web":null}}`,
			want: plan.Row{At: stamp(2), Event: "start", By: "ratchet", Step: "s-1", Title: "T", Trees: map[string]*string{"api": &api, "web": nil}},
		},
		{
			line: `{"at":"2026-12-21T09:14:03Z","event":"unready","by":"agent","reason":"why"}`,
			want: plan.Row{At: stamp(3), Event: "unready", By: "agent", Reason: "why"},
		},
		{
			line: `{"at":"2026-12-21T09:14:04Z","event":"gate","by":"ratchet","step":"s-1","title":"T","run":"make","repo":"api","dir":"sub","exit":3,"ms":7,"before":{"api":"a1"},"after":{"web":"w2"}}`,
			want: plan.Row{
				At: stamp(4), Event: "gate", By: "ratchet", Step: "s-1", Title: "T", Run: "make", Repo: "api", Dir: "sub",
				Exit: &exit, Millis: 7, Before: map[string]*string{"api": &api}, After: map[string]*string{"web": &web},
			},
		},
		{
			line: `{"at":"2026-12-21T09:14:05Z","event":"gate","by":"ratchet","step":"s-1","title":"T","run":"make","repo":"api","dir":"sub","exit":null,"ended":"timed-out","ms":8,"before":{},"after":{}}`,
			want: plan.Row{
				At: stamp(5), Event: "gate", By: "ratchet", Step: "s-1", Title: "T", Run: "make", Repo: "api", Dir: "sub",
				Ended: "timed-out", Millis: 8,
			},
		},
		{
			line: `{"at":"2026-12-21T09:14:06Z","event":"close","by":"ratchet","step":"s-1","title":"T","relied":` + reliedText + `,"trees":{"web":"w2"},"acks":["one","two"]}`,
			want: plan.Row{
				At: stamp(6), Event: "close", By: "ratchet", Step: "s-1", Title: "T", Relied: relied,
				Trees: map[string]*string{"web": &web}, Acks: []string{"one", "two"},
			},
		},
		{
			line: `{"at":"2026-12-21T09:14:07Z","event":"checked","by":"ratchet","step":"s-1","title":"T","relied":` + reliedText + `,"trees":{"api":"a1"}}`,
			want: plan.Row{
				At: stamp(7), Event: "checked", By: "ratchet", Step: "s-1", Title: "T", Relied: relied,
				Trees: map[string]*string{"api": &api},
			},
		},
		{
			line: `{"at":"2026-12-21T09:14:08Z","event":"reopen","by":"ratchet","step":"s-1","title":"T","reason":"why","run":"make"}`,
			want: plan.Row{At: stamp(8), Event: "reopen", By: "ratchet", Step: "s-1", Title: "T", Reason: "why", Run: "make"},
		},
		{
			line: `{"at":"2026-12-21T09:14:09Z","event":"ack","by":"user","via":"boss","step":"s-1","title":"T","ack":"matched","channel":"tool"}`,
			want: plan.Row{At: stamp(9), Event: "ack", By: "user", Via: "boss", Step: "s-1", Title: "T", Ack: "matched", Channel: "tool"},
		},
		{
			line: `{"at":"2026-12-21T09:14:10Z","event":"block","by":"agent","step":"s-1","title":"T","reason":"why","kind":"impossible"}`,
			want: plan.Row{At: stamp(10), Event: "block", By: "agent", Step: "s-1", Title: "T", Reason: "why", Kind: "impossible"},
		},
		{
			line: `{"at":"2026-12-21T09:14:11Z","event":"unblock","by":"user","step":"s-1","title":"T","note":"n"}`,
			want: plan.Row{At: stamp(11), Event: "unblock", By: "user", Step: "s-1", Title: "T", Note: "n"},
		},
		{
			line: `{"at":"2026-12-21T09:14:12Z","event":"skip","by":"agent","step":"s-1","title":"T","todo":"t-1","text":"words","reason":"why"}`,
			want: plan.Row{At: stamp(12), Event: "skip", By: "agent", Step: "s-1", Title: "T", Todo: "t-1", Text: "words", Reason: "why"},
		},
		{
			line: `{"at":"2026-12-21T09:14:13Z","event":"out_of_order","by":"user","step":"s-1","title":"T","todo":"t-1","steps":["s-2"],"plans":["p-3"]}`,
			want: plan.Row{
				At: stamp(13), Event: "out_of_order", By: "user", Step: "s-1", Title: "T", Todo: "t-1",
				Steps: []string{"s-2"}, Plans: []string{"p-3"},
			},
		},
		{
			line: `{"at":"2026-12-21T09:14:14Z","event":"park","by":"user","reason":"why"}`,
			want: plan.Row{At: stamp(14), Event: "park", By: "user", Reason: "why"},
		},
		{
			line: `{"at":"2026-12-21T09:14:15Z","event":"unpark","by":"agent","note":"n"}`,
			want: plan.Row{At: stamp(15), Event: "unpark", By: "agent", Note: "n"},
		},
	}
	events := map[plan.Event]struct{}{}
	for _, tt := range tests {
		events[tt.want.Event] = struct{}{}
		got, err := plan.ParseRow(tt.line)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s\nerror %v\nread %#v\nwant %#v", tt.line, err, got, tt.want)
			continue
		}
		if line, err := got.Encode(); err != nil || line != tt.line {
			t.Errorf("error %v, written as\n%s\nwant\n%s", err, line, tt.line)
		}
	}
	if len(events) != 14 {
		t.Errorf("rows of %d events", len(events))
	}
}

func TestTheDocumentsRows(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../docs/plan-format.md")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, after := range strings.Split(string(data), "\n```ratchet-record\n")[1:] {
		block, _, _ := strings.Cut(after, "\n```\n")
		for line := range strings.SplitSeq(block, "\n") {
			count++
			row, err := plan.ParseRow(line)
			if err != nil {
				t.Errorf("%s: %v", line, err)
			} else if written, err := row.Encode(); err != nil || written != line {
				t.Errorf("error %v, written as\n%s\nwant\n%s", err, written, line)
			}
		}
	}
	if count != 15 {
		t.Errorf("%d rows", count)
	}
}
