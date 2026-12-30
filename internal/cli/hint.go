package cli

import (
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

type hintContext struct {
	started      bool
	closed       bool
	step         string
	flags        string
	agentCommits bool
}

// nextHint chooses the first applicable action in AGC-6.
func nextHint(d *engine.Detail, h hintContext) string {
	if d.Error != nil {
		return "fix " + d.Path + " (" + atLine(d.Error.Line, d.Error.Message) + ")"
	}
	flags := d.ScopeFlags + h.flags
	list := "ratchet list " + scope.Quote(d.Path) + flags
	if d.Work == status.WorkParked.String() {
		if d.Run != nil {
			return "stop. The plan is parked while a run holds it"
		}
		return "stop. Parked: " + d.ParkedReason + ". After approval: ratchet plan append unpark " + scope.Quote(d.Path) + flags
	}
	if len(d.Steps) == 0 {
		return "write the steps in " + d.Path + ", then " + list
	}
	if h.step != "" {
		for _, step := range d.Steps {
			if step.ID == h.step && step.Status == status.StateWaitingForAcks.String() {
				return ackHint(step, d.Run != nil, flags)
			}
		}
	}
	first := slices.IndexFunc(d.Steps, func(s api.Step) bool { return s.Status != status.StateClosed.String() })
	for i, s := range d.Steps {
		if s.Status == status.StateClosed.String() || i != first && !hasTodo(s, "in-progress") {
			continue
		}
		if marker, found := stepMarker(s, api.MarkerKindBlocked); found {
			text := "stop and tell the user why the step is blocked: " + marker.Reason
			return text + ". After it is resolved: ratchet plan append unblock " + scope.Quote(s.ID) + flags
		}
	}
	for _, s := range d.Steps {
		if s.Status == status.StateClosed.String() {
			continue
		}
		for _, todo := range s.Todos {
			if todo.State != "in-progress" {
				continue
			}
			text := "finish " + todo.ID + " " + todo.Text + ", then ratchet done " + scope.Quote(todo.ID) + flags
			if h.started {
				text += ". Finish or reset the todo before stopping"
				if d.Run == nil && len(s.Acks) > 0 {
					text += ". ratchet done " + scope.Quote(s.ID) + flags + " hands back to a user for acks"
				}
			}
			return text
		}
	}
	for i, s := range d.Steps {
		if i != first && s.Status != status.StateWorking.String() || s.Status == status.StateWaitingForAcks.String() || hasTodo(s, "open") {
			continue
		}
		closing := "ratchet done " + scope.Quote(s.ID) + flags
		if d.Run != nil {
			return "the run closes the step when the executor ends its turn as done"
		}
		if s.Error != nil {
			text := "fix the unknown gate: " + s.Error.Message
			if len(s.Error.Fix) > 0 {
				text += ". " + strings.Join(s.Error.Fix, ", then ")
			}
			return text + ", then " + closing
		}
		if marker, found := stepMarker(s, api.MarkerKindReopened); found {
			return "make the change requested by the reopen: " + marker.Reason + ", then " + closing
		}
		switch {
		case len(s.Acks) > 0:
			return closing + " to prepare the step for acks"
		case len(s.Gates) > 0:
			return closing + " to run the gate and close the step. To run the gate first: ratchet gate " + scope.Quote(s.ID) + flags
		default:
			return closing + " to close the step"
		}
	}
	if first >= 0 && d.Steps[first].Status == status.StateWaitingForAcks.String() {
		return ackHint(d.Steps[first], d.Run != nil, flags)
	}

	commit, stepCommit := "", ""
	switch {
	case h.closed && d.Run == nil && h.agentCommits:
		commit = " Commit the step's work, including the plan file."
		stepCommit = commit
	case h.closed && d.Run == nil:
		commit = " Ask the user whether to commit the work."
	}
	if first == -1 {
		if len(d.Warnings) > 0 && d.Work != status.WorkFinished.String() {
			return "stop. " + d.Warnings[0].Message
		}
		return "stop. The plan is finished." + commit + " Then ratchet list" + flags
	}
	if len(d.WaitingOn) > 0 {
		var dependencies []string
		for _, on := range d.WaitingOn {
			text := waitingOn(on)
			if on.ID != "" {
				text += " " + on.ID
			}
			dependencies = append(dependencies, text)
		}
		return "wait for " + strings.Join(dependencies, ", ") + " before starting the plan"
	}
	if d.ReadyToLand && !slices.ContainsFunc(d.Steps, func(s api.Step) bool {
		return s.AfterLanding && (hasTodo(s, "in-progress") || hasTodo(s, "done"))
	}) {
		return "stop. The plan is ready to land." + commit + " After landing: ratchet start " + scope.Quote(d.Steps[first].ID) + flags
	}
	s := d.Steps[first]
	if s.Status == status.StateWorking.String() {
		for _, todo := range s.Todos {
			if todo.State == "open" {
				return "ratchet start " + scope.Quote(todo.ID) + flags + " to begin " + todo.Text + "." + stepCommit
			}
		}
	}
	return "ratchet start " + scope.Quote(s.ID) + flags + " to begin " + s.Title + "." + stepCommit
}

func ackHint(step api.Step, running bool, flags string) string {
	if running {
		return "the run closes the step when the executor ends its turn as done"
	}
	var missing, names []string
	for _, ack := range step.Acks {
		if !ack.Given {
			missing = append(missing, ack.Name+": "+ack.Claim)
			names = append(names, scope.Quote(ack.Name))
		}
	}
	return "stop and hand back to the user for " + strings.Join(missing, ", ") +
		". After approval: ratchet plan append ack " + scope.Quote(step.ID) + " " + strings.Join(names, " ") + flags
}

func hasTodo(s api.Step, state string) bool {
	return slices.ContainsFunc(s.Todos, func(t api.Todo) bool { return t.State == state })
}

func stepMarker(s api.Step, kind api.MarkerKind) (api.Marker, bool) {
	for _, marker := range s.Markers {
		if marker.Kind == kind {
			return marker, true
		}
	}
	return api.Marker{}, false
}

func addChangeHints(p *page, e engine.Engine, q scope.Request, results []api.Result, h hintContext) {
	var seen []string
	var hints []string
	for _, r := range results {
		if !r.OK && r.Close == nil || slices.Contains(seen, r.Plan) {
			continue
		}
		seen = append(seen, r.Plan)
		d, err := e.Detail(q, r.Plan)
		if err != nil && r.Kind == api.ItemKindPlan && r.PlanID != "" {
			single := q
			single.Plan, single.Folder = r.ID, ""
			d, err = e.Detail(single, r.PlanID)
		}
		if err == nil {
			hints = append(hints, nextHint(d, h))
		}
	}
	if len(hints) > 0 {
		p.add("", plain("next: "+strings.Join(hints, " | ")))
	}
}
