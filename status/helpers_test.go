package status_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

const frontPrefix = "---\nratchet: 1\nplan: p-1234abcd\nrepos: [api]\n---\n"

// section is a step with a block of the lines, which may be empty, and todos
// with the marks, one for each.
func section(title, block string, marks ...string) string {
	out := "## " + title + "\n\n"
	if block != "" {
		out += "```ratchet\n" + block + "\n```\n\n"
	}
	for i, mark := range marks {
		out += fmt.Sprintf("- [%s] %s %d\n", mark, title, i+1)
	}
	return out + "\n"
}

// parse returns a plan that can be read, and each step's ID by its title.
func parse(t *testing.T, content string) (*plan.Plan, map[string]string) {
	t.Helper()
	p := plan.Parse([]byte(content))
	if !p.IsPlan || len(p.Errors) > 0 {
		t.Fatalf("errors %v in\n%s", p.Errors, content)
	}
	ids := map[string]string{}
	for _, s := range p.Steps() {
		ids[s.Title] = s.ID
	}
	return p, ids
}

// with parses the body with the rows as its record.
func with(t *testing.T, body string, rows ...plan.Row) *plan.Plan {
	t.Helper()
	var record strings.Builder
	record.WriteString("## Record\n\n```ratchet-record\n")
	for _, row := range rows {
		line, err := row.Encode()
		if err != nil {
			t.Fatal(err)
		}
		record.WriteString(line + "\n")
	}
	record.WriteString("```\n")
	p, _ := parse(t, body+record.String())
	return p
}

// idsOf returns the IDs that the body's steps have.
func idsOf(t *testing.T, body string) map[string]string {
	t.Helper()
	_, ids := parse(t, body)
	return ids
}

func report(t *testing.T, p *plan.Plan, met ...string) *status.Report {
	t.Helper()
	ready := map[string]bool{}
	for _, id := range met {
		ready[id] = true
	}
	r, err := status.Steps(p, ready)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// stepOf returns the status of the step with the title.
func stepOf(t *testing.T, p *plan.Plan, title string) status.Step {
	t.Helper()
	r := report(t, p)
	i := slices.IndexFunc(r.Steps, func(s status.Step) bool { return s.Title == title })
	if i < 0 {
		t.Fatalf("no step %q", title)
	}
	return r.Steps[i]
}

// stamp is a time n seconds into the fixtures' day.
func stamp(n int) time.Time {
	return time.Date(2026, 12, 21, 9, 0, n, 0, time.UTC)
}

func trees(pairs ...string) map[string]*string {
	out := map[string]*string{}
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] == "null" {
			out[pairs[i]] = nil
			continue
		}
		out[pairs[i]] = &pairs[i+1]
	}
	return out
}

func row(event plan.Event, by plan.Role, step string, at int) plan.Row {
	return plan.Row{At: stamp(at), Event: event, By: by, Step: step, Title: "as it was"}
}

// gate is a pass of the command in the repository api.
func gate(step string, at int, run string) plan.Row {
	exit := 0
	r := row(plan.EventGate, plan.RoleRatchet, step, at)
	r.Run, r.Repo, r.Dir, r.Exit = run, "api", ".", &exit
	r.Before, r.After = trees("api", "t1"), trees("api", "t1")
	return r
}

// failed is a gate row of the command that exited 1.
func failed(step string, at int) plan.Row {
	r := gate(step, at, "make check")
	exit := 1
	r.Exit = &exit
	return r
}

// pass names the pass of gate(step, at, run).
func pass(step string, at int, run string) plan.Relied {
	return plan.Relied{Run: run, Repo: "api", Dir: ".", Step: step, At: stamp(at)}
}

func closeRow(step string, at int, relied []plan.Relied, acks ...string) plan.Row {
	r := row(plan.EventClose, plan.RoleRatchet, step, at)
	r.Relied, r.Trees, r.Acks = relied, trees("api", "t1"), acks
	return r
}

func checked(step string, at int, relied ...plan.Relied) plan.Row {
	r := row(plan.EventChecked, plan.RoleRatchet, step, at)
	r.Relied, r.Trees = relied, trees("api", "t1")
	return r
}

func ack(step string, at int, name string) plan.Row {
	r := row(plan.EventAck, plan.RoleUser, step, at)
	r.Ack, r.Channel = name, "cli"
	return r
}

func reopen(step string, at int, reason string) plan.Row {
	r := row(plan.EventReopen, plan.RoleAgent, step, at)
	r.Reason = reason
	return r
}

func blockRow(step string, at int, reason string) plan.Row {
	r := row(plan.EventBlock, plan.RoleAgent, step, at)
	r.Reason = reason
	return r
}

func unblock(step string, at int) plan.Row {
	return row(plan.EventUnblock, plan.RoleAgent, step, at)
}

func skip(step string, at int, todo string) plan.Row {
	r := row(plan.EventSkip, plan.RoleAgent, step, at)
	r.Todo, r.Text, r.Reason = todo, "a todo", "not needed"
	return r
}

func ahead(step string, at int, steps, plans []string) plan.Row {
	r := row(plan.EventOutOfOrder, plan.RoleUser, step, at)
	r.Todo, r.Steps, r.Plans = "t-000000", steps, plans
	return r
}

// given lists a step's acks, each as name=given or name=missing.
func given(t *testing.T, s status.Step) string {
	t.Helper()
	acks, err := s.Acks()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range acks {
		state := "missing"
		if a.Given != nil {
			state = "given"
		}
		out = append(out, a.Name+"="+state)
	}
	return strings.Join(out, " ")
}

func lines(rows []plan.Row) []int {
	var out []int
	for _, r := range rows {
		out = append(out, r.Line)
	}
	return out
}

// unbackedParts lists what a step's unbacked rows are missing, each with the
// index of its row in the record.
func unbackedParts(p *plan.Plan, s status.Step) []string {
	var out []string
	for _, u := range s.Unbacked {
		i := slices.IndexFunc(p.Rows, func(r plan.Row) bool { return r.Line == u.Row.Line })
		for _, part := range u.Missing {
			out = append(out, fmt.Sprintf("row %d: %s", i, part))
		}
	}
	return out
}
