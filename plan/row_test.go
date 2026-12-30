package plan_test

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// generator makes rows with what a hand or a title can put in them.
type generator struct {
	*rand.Rand
}

func (g generator) text() string {
	pieces := []string{"a", "Z", " ", `"`, `\`, "\n", "\t", "\r", "<", ">", "&", "é", "e\u0301", "\u2028", "😀", "{", "}", ",", ":", "`", "\x00", "\x1b"}
	var out strings.Builder
	for range g.IntN(8) {
		out.WriteString(pieces[g.IntN(len(pieces))])
	}
	return out.String()
}

// some is text that is there.
func (g generator) some() string { return "x" + g.text() }

func (g generator) list() []string {
	var out []string
	for range g.IntN(3) {
		out = append(out, g.text())
	}
	return out
}

func (g generator) trees() map[string]*string {
	var out map[string]*string
	for range g.IntN(3) {
		if out == nil {
			out = map[string]*string{}
		}
		var tree *string
		if g.IntN(2) == 0 {
			s := g.text()
			tree = &s
		}
		out[g.text()] = tree
	}
	return out
}

func (g generator) stamp() time.Time {
	return time.Date(2000+g.IntN(100), time.Month(1+g.IntN(12)), 1+g.IntN(28), g.IntN(24), g.IntN(60), g.IntN(60), 0, time.UTC)
}

func (g generator) one(values ...string) string { return values[g.IntN(len(values))] }

func (g generator) maybe(value string) string {
	if g.IntN(2) == 0 {
		return ""
	}
	return value
}

func (g generator) relied() []plan.Relied {
	var out []plan.Relied
	for range g.IntN(3) {
		out = append(out, plan.Relied{
			Run: g.text(), Repo: g.text(), Dir: g.text(), Step: g.text(),
			At: g.stamp(), Reused: g.IntN(2) == 0,
		})
	}
	return out
}

// writers holds, for each event of STA-2, who may write it and what fills the
// fields of its row. It is written from the document's table and not from the
// code's.
var writers = map[plan.Event]struct {
	by   string
	fill func(g generator, r *plan.Row)
}{
	"ready": {
		by:   "ua",
		fill: func(g generator, r *plan.Row) { r.Contract, r.Text = g.text(), g.text() },
	},
	"start": {
		by:   "r",
		fill: func(g generator, r *plan.Row) { r.Trees = g.trees() },
	},
	"unready": {
		by:   "ua",
		fill: func(g generator, r *plan.Row) { r.Reason = g.maybe(g.some()) },
	},
	"gate": {
		by: "r",
		fill: func(g generator, r *plan.Row) {
			r.Run, r.Repo, r.Dir, r.Millis = g.text(), g.text(), g.text(), int64(g.IntN(1e9))
			r.Before, r.After = g.trees(), g.trees()
			if g.IntN(2) == 0 {
				exit := g.IntN(256)
				r.Exit = &exit
			} else {
				r.Ended = plan.Ended(g.one("timed-out", "killed", "not-started"))
			}
		},
	},
	"close": {
		by:   "r",
		fill: func(g generator, r *plan.Row) { r.Relied, r.Trees, r.Acks = g.relied(), g.trees(), g.list() },
	},
	"checked": {
		by:   "r",
		fill: func(g generator, r *plan.Row) { r.Relied, r.Trees = g.relied(), g.trees() },
	},
	"reopen": {
		by:   "uar",
		fill: func(g generator, r *plan.Row) { r.Reason, r.Run = g.some(), g.maybe(g.some()) },
	},
	"ack": {
		by: "ua",
		fill: func(g generator, r *plan.Row) {
			r.Ack, r.Channel = g.text(), plan.Channel(g.one("cli", "prompt", "relay", "tool"))
		},
	},
	"block": {
		by: "ua",
		fill: func(g generator, r *plan.Row) {
			r.Reason, r.Kind = g.some(), plan.BlockKind(g.maybe(g.one("impossible", "unnecessary")))
		},
	},
	"unblock": {
		by:   "ua",
		fill: func(g generator, r *plan.Row) { r.Note = g.maybe(g.some()) },
	},
	"skip": {
		by:   "ua",
		fill: func(g generator, r *plan.Row) { r.Todo, r.Text, r.Reason = g.text(), g.text(), g.some() },
	},
	"out_of_order": {
		by: "ua",
		fill: func(g generator, r *plan.Row) {
			r.Todo, r.Steps, r.Plans = g.text(), g.list(), g.list()
		},
	},
	"park": {
		by:   "ua",
		fill: func(g generator, r *plan.Row) { r.Reason = g.some() },
	},
	"unpark": {
		by:   "ua",
		fill: func(g generator, r *plan.Row) { r.Note = g.maybe(g.some()) },
	},
}

// The events that are not of a step.
var planEvents = []plan.Event{"ready", "unready", "park", "unpark"}

func (g generator) row(event plan.Event) plan.Row {
	w := writers[event]
	roles := map[byte]plan.Role{'u': "user", 'a': "agent", 'r': "ratchet"}
	r := plan.Row{At: g.stamp(), Event: event, By: roles[w.by[g.IntN(len(w.by))]], Via: g.maybe(g.some())}
	if !slices.Contains(planEvents, event) {
		r.Step, r.Title = g.some(), g.text()
	}
	w.fill(g, &r)
	// STA-2 has via name the tool.
	if r.Channel == "tool" && r.Via == "" {
		r.Via = g.some()
	}
	return r
}

// Every field of a row of each event is written, and read back from a plan's
// record.
func TestARowIsReadBackAsItWasWritten(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-2/1")

	g := generator{Rand: rand.New(rand.NewPCG(1, 2))}
	if len(writers) != 14 {
		t.Fatalf("%d events", len(writers))
	}
	for event := range writers {
		var rows []plan.Row
		var lines strings.Builder
		for i := range 50 {
			row := g.row(event)
			line, err := row.Encode()
			if err != nil {
				t.Fatalf("%+v: %v", row, err)
			}
			lines.WriteString(line + "\n")
			row.Line = 8 + i
			rows = append(rows, row)
		}
		p := plan.Parse([]byte(frontPrefix + "## Record\n\n```ratchet-record\n" + lines.String() + "```\n"))
		if p.Errors != nil || len(p.Rows) != len(rows) {
			t.Fatalf("%s: %d rows, errors %q", event, len(p.Rows), errorsOf(p))
		}
		for i, got := range p.Rows {
			if !reflect.DeepEqual(got, rows[i]) {
				t.Fatalf("read    %#v\nwritten %#v", got, rows[i])
			}
		}
	}
}

// The expected lines are written by hand, in the order of STA-1 and STA-2.
func TestTheOrderOfARowsKeys(t *testing.T) {
	t.Parallel()

	a, exit := "abc", 0
	at := time.Date(2026, 12, 21, 9, 14, 40, 0, time.FixedZone("east", 3600))
	for _, tt := range []struct {
		row  plan.Row
		want string
	}{
		{
			row: plan.Row{
				At: at, Event: "gate", By: "ratchet", Step: "s-1", Title: "<a> & é",
				Run: "make", Repo: "api", Dir: ".", Exit: &exit, Millis: 5,
				Before: map[string]*string{"web": nil, "api": &a},
			},
			want: `{"at":"2026-12-21T08:14:40Z","event":"gate","by":"ratchet","step":"s-1","title":"<a> & é","run":"make","repo":"api","dir":".","exit":0,"ms":5,"before":{"api":"abc","web":null},"after":{}}`,
		},
		{
			row: plan.Row{At: at, Event: "close", By: "ratchet", Via: "boss", Step: "s-1", Title: "t", Relied: []plan.Relied{
				{
					Run:    "make",
					Repo:   "api",
					Dir:    ".",
					Step:   "s-1",
					At:     at,
					Reused: true,
				},
			}},
			want: `{"at":"2026-12-21T08:14:40Z","event":"close","by":"ratchet","via":"boss","step":"s-1","title":"t","relied":[{"run":"make","repo":"api","dir":".","step":"s-1","at":"2026-12-21T08:14:40Z","reused":true}],"trees":{},"acks":[]}`,
		},
	} {
		t.Run(string(tt.row.Event), func(t *testing.T) {
			t.Parallel()
			got, err := tt.row.Encode()
			if err != nil || got != tt.want {
				t.Errorf("error %v, line\n%s\nwant\n%s", err, got, tt.want)
			}
		})
	}
}

// Each row is one that could be written but for what its name says.
func TestARowThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 21, 9, 14, 40, 0, time.UTC)
	park := plan.Row{At: at, Event: "park", By: "user", Reason: "r"}
	ack := plan.Row{At: at, Event: "ack", By: "user", Step: "s", Channel: "cli"}
	close := plan.Row{At: at, Event: "close", By: "ratchet", Step: "s"}
	gate := plan.Row{At: at, Event: "gate", By: "ratchet", Step: "s", Ended: "killed"}
	edit := func(row plan.Row, change func(r *plan.Row)) plan.Row {
		change(&row)
		return row
	}
	// A list or a map with nothing in it is the same as none.
	empty := edit(close, func(r *plan.Row) {
		r.Trees, r.Acks, r.Relied = map[string]*string{}, []string{}, []plan.Relied{}
	})
	ahead := plan.Row{At: at, Event: "out_of_order", By: "user", Step: "s", Steps: []string{}, Plans: []string{}}
	for _, row := range []plan.Row{park, ack, close, gate, empty, ahead} {
		if _, err := row.Encode(); err != nil {
			t.Fatal(err)
		}
	}
	const other = "would not be read back as it is"
	for name, tt := range map[string]struct {
		row  plan.Row
		want string
	}{
		"no event": {
			row:  edit(park, func(r *plan.Row) { r.Event = "" }),
			want: "unknown event",
		},
		"an unknown event": {
			row:  edit(park, func(r *plan.Row) { r.Event = "closed" }),
			want: "unknown event",
		},
		"the wrong role": {
			row:  edit(close, func(r *plan.Row) { r.By = "agent" }),
			want: "cannot be written by",
		},
		"no exit or ended": {
			row:  edit(gate, func(r *plan.Row) { r.Ended = "" }),
			want: `has to have "ended"`,
		},
		"no channel": {
			row:  edit(ack, func(r *plan.Row) { r.Channel = "" }),
			want: "has to be one of",
		},
		"a tool with no via": {
			row:  edit(ack, func(r *plan.Row) { r.Channel = "tool" }),
			want: `needs "via"`,
		},
		"no time": {
			row:  edit(park, func(r *plan.Row) { r.At = time.Time{} }),
			want: "no time",
		},
		"a pass with no time": {
			row:  edit(close, func(r *plan.Row) { r.Relied = []plan.Relied{{}} }),
			want: "no time",
		},
		"a fraction": {
			row:  edit(park, func(r *plan.Row) { r.At = at.Add(time.Millisecond) }),
			want: other,
		},
		"not UTF-8": {
			row:  edit(park, func(r *plan.Row) { r.Reason = "a\xff" }),
			want: other,
		},
		"not UTF-8 in a list": {
			row:  edit(close, func(r *plan.Row) { r.Acks = []string{"a\xff"} }),
			want: other,
		},
		"a field of another": {
			row:  edit(park, func(r *plan.Row) { r.Step = "s" }),
			want: other,
		},
		"a map of another": {
			row:  edit(park, func(r *plan.Row) { r.Trees = map[string]*string{"a": nil} }),
			want: other,
		},
		"a list of another": {
			row:  edit(park, func(r *plan.Row) { r.Plans = []string{"p"} }),
			want: other,
		},
		"no reason": {
			row:  edit(park, func(r *plan.Row) { r.Reason = "" }),
			want: `"reason": is empty`,
		},
		"no step": {
			row:  edit(close, func(r *plan.Row) { r.Step = "" }),
			want: `"step": is empty`,
		},
		"negative time taken": {
			row:  edit(gate, func(r *plan.Row) { r.Millis = -1 }),
			want: "0 or more",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			line, err := tt.row.Encode()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q; line %s", err, tt.want, line)
			}
		})
	}
}

// What a line can hold that a row cannot keep, or that says nothing, is
// refused. A field that may be left out is left out, not written empty.
func TestAValueThatIsRefused(t *testing.T) {
	t.Parallel()

	const headPrefix = `{"at":"2026-12-21T09:14:40Z",`
	const step = `"step":"s","title":"t",`
	const half = `has a \u escape of half a surrogate pair`
	for name, tt := range map[string]struct {
		line string
		want string
	}{
		"an empty via": {
			line: headPrefix + `"event":"park","by":"user","via":"","reason":"r"}`,
			want: `"via": is empty`,
		},
		"an empty unready": {
			line: headPrefix + `"event":"unready","by":"user","reason":""}`,
			want: `"reason": is empty`,
		},
		"an empty run": {
			line: headPrefix + `"event":"reopen","by":"user",` + step + `"reason":"r","run":""}`,
			want: `"run": is empty`,
		},
		"an empty note": {
			line: headPrefix + `"event":"unpark","by":"user","note":""}`,
			want: `"note": is empty`,
		},
		"an empty kind": {
			line: headPrefix + `"event":"block","by":"user",` + step + `"reason":"r","kind":""}`,
			want: `"kind": is empty`,
		},
		"an empty ended": {
			line: headPrefix + `"event":"gate","by":"ratchet",` + step + `"run":"r","repo":"a","dir":".","exit":0,"ended":"","ms":1,"before":{},"after":{}}`,
			want: `"ended": is empty`,
		},
		"an empty step": {
			line: headPrefix + `"event":"unblock","by":"user","step":"","title":"t"}`,
			want: `"step": is empty`,
		},
		"an empty reason": {
			line: headPrefix + `"event":"park","by":"user","reason":""}`,
			want: `"reason": is empty`,
		},
		"a negative ms": {
			line: headPrefix + `"event":"gate","by":"ratchet",` + step + `"run":"r","repo":"a","dir":".","exit":0,"ms":-1,"before":{},"after":{}}`,
			want: `"ms": has to be 0 or more`,
		},
		"a high surrogate": {
			line: headPrefix + `"event":"park","by":"user","reason":"\ud800"}`,
			want: half,
		},
		"a low surrogate": {
			line: headPrefix + `"event":"park","by":"user","reason":"a\uDC00"}`,
			want: half,
		},
		"two high ones": {
			line: headPrefix + `"event":"park","by":"user","reason":"\ud800\ud800\udc00"}`,
			want: half,
		},
		"before a letter": {
			line: headPrefix + `"event":"park","by":"user","reason":"\ud800\u0041"}`,
			want: half,
		},
		"in a key of a map": {
			line: headPrefix + `"event":"start","by":"ratchet",` + step + `"trees":{"\udfff":null}}`,
			want: half,
		},
		"a tool with no via": {
			line: headPrefix + `"event":"ack","by":"user",` + step + `"ack":"a","channel":"tool"}`,
			want: `has the "channel" tool, so it needs "via" to name the tool`,
		},
		"not UTF-8": {
			line: headPrefix + `"event":"park","by":"user","reason":"` + "\xff\"}",
			want: "is not valid UTF-8",
		},
		"a zero time": {
			line: `{"at":"0001-01-01T00:00:00Z","event":"park","by":"user","reason":"r"}`,
			want: `has an "at" of zero, which is no time`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := plan.ParseRow(tt.line); err == nil || err.Error() != tt.want {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
	// A whole pair, and a backslash before a u, are not halves.
	for _, reason := range []string{`\ud83d\ude00`, `\\ud800`, `\u0041\n\\`} {
		if _, err := plan.ParseRow(headPrefix + `"event":"park","by":"user","reason":"` + reason + `"}`); err != nil {
			t.Errorf("%s: %v", reason, err)
		}
	}
}

// Only the roles of STA-2 can write an event's row.
func TestWhoWritesARow(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-2/2")

	g := generator{Rand: rand.New(rand.NewPCG(3, 4))}
	for event, w := range writers {
		for letter, role := range map[string]plan.Role{"u": "user", "a": "agent", "r": "ratchet"} {
			row := g.row(event)
			row.By = role
			_, err := row.Encode()
			if allowed := strings.Contains(w.by, letter); (err == nil) != allowed {
				t.Errorf("a %q row by %q: %v", event, role, err)
			}
		}
	}
}

// A field that may be left out is not written when it is empty.
func TestARowWithoutItsOptionalFields(t *testing.T) {
	t.Parallel()

	const headPrefix = `{"at":"2026-12-21T09:14:40Z",`
	for name, line := range map[string]string{
		"unready": headPrefix + `"event":"unready","by":"user"}`,
		"reopen":  headPrefix + `"event":"reopen","by":"ratchet","step":"s","title":"t","reason":"r"}`,
		"block":   headPrefix + `"event":"block","by":"agent","step":"s","title":"t","reason":"r"}`,
		"unblock": headPrefix + `"event":"unblock","by":"user","step":"s","title":"t"}`,
		"unpark":  headPrefix + `"event":"unpark","by":"user"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			row, err := plan.ParseRow(line)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := row.Encode(); err != nil || got != line {
				t.Errorf("error %v, written as\n%s\nwant\n%s", err, got, line)
			}
		})
	}
}

// The events whose rows have the step fields, as STA-2's table lists them.
func TestWhichEventsNameAStep(t *testing.T) {
	t.Parallel()

	for event, want := range map[plan.Event]bool{
		"ready": false, "start": true, "unready": false, "gate": true, "close": true, "checked": true,
		"reopen": true, "ack": true, "block": true, "unblock": true, "skip": true, "out_of_order": true,
		"park": false, "unpark": false, "closed": false,
	} {
		if got := event.OfStep(); got != want {
			t.Errorf("%q: %t", event, got)
		}
	}
}
