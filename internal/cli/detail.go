package cli

import (
	"slices"
	"strconv"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// detailPage is the detail view as text (STA-11).
func detailPage(d *engine.Detail) page {
	var p page
	p.add("", cell{text: d.Title, style: styleBold})
	p.add("", cell{text: d.ID, style: styleDim}, plain(d.Path))
	p.add("", word(d.Word), cell{text: flagsText(d.PlanFacts, d.Flags), style: styleYellow})
	field := func(name, value string) {
		if value != "" {
			p.add("", plain(name+": "+value))
		}
	}
	field("approval", d.Approval)
	field("work", d.Work)
	land := "no"
	if d.ReadyToLand {
		land = "yes"
	}
	field("ready to land", land)
	field("priority", d.Priority)
	field("group", d.Group)
	if d.Approval == status.ApprovalChangedSinceReady.String() || d.Approval == status.ApprovalEditedSinceReady.String() {
		field("marked ready at", d.ReadyAt)
	}
	field("parked", d.ParkedReason)
	field("steps closed", counts(d.StepCounts.Closed, d.StepCounts.Total))
	if d.Run != nil {
		text := "a run holds the plan"
		if d.Run.PID != nil {
			text += ", process " + strconv.Itoa(*d.Run.PID)
		}
		if d.Run.Started != "" {
			text += ", started " + d.Run.Started
		}
		p.add("", plain(text))
	}
	addWarnings(&p, "", d.Warnings)

	section := func(title string, any bool) {
		if any {
			p.blank()
			p.add("", cell{text: title, style: styleBold})
		}
	}
	section("dependencies", len(d.Dependencies) > 0)
	for _, on := range d.Dependencies {
		if on.Title == nil {
			p.row("dependencies", "  ", plain(on.Entry), plain(on.Reason))
			continue
		}
		var state string
		switch {
		case on.Reason != "":
			state = "waiting: " + on.Reason
		case on.Met:
			state = "met, " + counts(*on.Closed, *on.BeforeLanding) + " steps closed"
		case on.ParkedReason != "":
			state = "parked: " + on.ParkedReason
		default:
			state = "waiting, " + counts(*on.Closed, *on.BeforeLanding) + " steps closed"
		}
		p.row("dependencies", "  ", plain(*on.Title), cell{text: on.ID, style: styleDim}, plain(state))
	}
	section("waited on by", len(d.WaitedOnBy) > 0)
	for _, by := range d.WaitedOnBy {
		p.row("waiting", "  ", plain(by.Title), cell{text: by.ID, style: styleDim})
	}
	for _, step := range d.Steps {
		stepPage(&p, d, step)
	}
	section("detached steps", len(d.DetachedGroups) > 0)
	for _, group := range d.DetachedGroups {
		rows := " rows"
		if group.Rows == 1 {
			rows = " row"
		}
		p.row("detached", "  ", cell{text: group.Step, style: styleDim}, plain(group.Title), plain(strconv.Itoa(group.Rows)+rows))
	}
	section("detached skips", len(d.DetachedSkips) > 0)
	for _, skip := range d.DetachedSkips {
		p.add("  ", cell{text: skip.Step, style: styleDim}, cell{text: skip.Todo, style: styleDim}, plain(skip.Text+": "+skip.Reason))
	}
	return p
}

var marks = map[string]string{"open": " ", "in-progress": "/", "done": "x", "skipped": "-"}

func stepPage(p *page, d *engine.Detail, step api.Step) {
	states := []string{step.Status}
	for _, m := range step.Markers {
		states = append(states, markerText(m))
	}
	if step.AfterLanding {
		states = append(states, "after landing")
	}
	done, skipped := 0, 0
	for _, todo := range step.Todos {
		switch todo.State {
		case "done":
			done++
		case "skipped":
			skipped++
		}
	}
	progress := strconv.Itoa(done) + " of " + strconv.Itoa(len(step.Todos)) + " done"
	if skipped > 0 {
		progress += ", " + strconv.Itoa(skipped) + " skipped"
	}
	p.blank()
	p.add("", cell{text: step.ID, style: styleDim}, cell{text: step.Title, style: styleBold}, plain(strings.Join(states, ", ")), plain(progress))

	p.add("  ", plain("todos"))
	for _, todo := range step.Todos {
		lines := d.Lines[todo.ID]
		cells := []cell{plain("[" + marks[todo.State] + "] " + todo.ID), plain(first(lines))}
		if todo.Reason != "" {
			cells = append(cells, plain("(skipped: "+todo.Reason+")"))
		}
		p.add("    ", cells...)
		for _, more := range rest(lines) {
			p.add("        ", plain(more))
		}
	}
	if len(step.Gates) > 0 {
		p.add("  ", plain("gates"))
	}
	for _, gate := range step.Gates {
		never := ""
		if gate.NotReusable != "" {
			never = "(never reused: " + gate.NotReusable + ")"
		}
		reused := ""
		if gate.Reused && gate.Latest != nil && gate.Latest.Outcome != api.OutcomeReused {
			reused = "the latest close reused an earlier pass"
		}
		p.add("    ", plain(gate.Command), plain("("+gate.Repo+", "+gate.Dir+")"), result(gate.Latest), plain(reused),
			plain(never))
	}
	if step.Error != nil {
		p.add("  ", cell{text: "gate unknown: " + atLine(step.Error.Line, step.Error.Message), style: styleRed})
		for _, fix := range step.Error.Fix {
			p.add("  ", plain("fix: "+fix))
		}
	}
	if unfinished := step.UnfinishedGate; unfinished != nil {
		said := "the gate that started at " + unfinished.Started + " was interrupted"
		if unfinished.State == string(gate.LogStateRunning) {
			said = "a gate has been running since " + unfinished.Started
		}
		p.add("  ", cell{text: said + ", log " + unfinished.Log, style: styleYellow})
	}
	if len(step.Acks) > 0 {
		p.add("  ", plain("acks"))
	}
	var missing []string
	for _, ack := range step.Acks {
		state := "missing"
		if ack.Given {
			state = "given at " + ack.At + " by " + ack.Channel
		} else {
			missing = append(missing, ack.Name)
		}
		if ack.Claim != "" {
			state += ": " + ack.Claim
		}
		p.add("    ", plain(ack.Name), plain(state))
	}
	if need := needs(d, step, done+skipped == len(step.Todos), missing); need != "" {
		p.add("  ", cell{text: "needs" + need, style: styleYellow})
	}
}

// needs says what the close of a step whose todos are all closed waits for.
func needs(d *engine.Detail, step api.Step, todosClosed bool, missing []string) string {
	closing := "ratchet done " + scope.Quote(step.ID) + d.ScopeFlags
	switch {
	// No step of a parked plan can be closed (STA-7).
	case d.Work == status.WorkParked.String() || !todosClosed || step.Status == status.StateClosed.String():
		return ""
	case d.Run != nil:
		return ": the run closes the step when the attempt ends"
	case step.Status != status.StateWaitingForAcks.String():
		if step.Error != nil {
			return ": a gate that is known, then " + closing
		}
		return ": " + closing
	}
	return " the acks: " + strings.Join(missing, ", ")
}

func markerText(m api.Marker) string {
	switch m.Kind {
	case api.MarkerKindBlocked, api.MarkerKindReopened:
		return string(m.Kind) + ": " + m.Reason
	case api.MarkerKindStartedAhead:
		text := "started ahead of " + strings.Join(slices.Concat(m.Steps, m.Plans), " ") + " by " + m.By
		if m.Via != "" {
			text += " via " + m.Via
		}
		return text + " at " + m.At
	case api.MarkerKindOpenTodos:
		return "with open todos"
	case api.MarkerKindCloseNotBacked:
		return "close not backed: " + m.Reason
	}
	return string(m.Kind)
}

// result is a gate command's latest result.
func result(run *api.GateRun) cell {
	if run == nil {
		return plain("not run yet")
	}
	took := " at " + run.At + " in " + strconv.FormatFloat(run.Seconds, 'f', -1, 64) + "s"
	switch run.Outcome {
	case api.OutcomePassed:
		return cell{text: "passed" + took, style: styleGreen}
	case api.OutcomeReused:
		return cell{text: "reused the pass of " + run.At, style: styleGreen}
	case api.OutcomeTimedOut:
		return cell{text: "timed out" + took, style: styleRed}
	case api.OutcomeFailed, api.OutcomeCanceled, api.OutcomeNotRun:
	}
	if run.Exit != nil {
		took += " (exit " + strconv.Itoa(*run.Exit) + ")"
	}
	return cell{text: string(run.Outcome) + took, style: styleRed}
}
