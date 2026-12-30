package engine

import (
	"slices"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

var (
	workFinished = status.WorkFinished.String()
	workParked   = status.WorkParked.String()
)

// todoStates are what JSON writes for a todo's state.
var todoStates = map[plan.State]string{
	plan.StateOpen: "open", plan.StateInProgress: "in-progress", plan.StateDone: "done", plan.StateSkipped: "skipped",
}

// Detail is the detail view of one plan (STA-11).
type Detail struct {
	// Detail is the plan data shared by JSON and text views.
	api.Detail
	// Shown is the status label, flags, and group for the text view.
	Shown
	// Lines holds the text of each todo as its file breaks it, by the todo's
	// ID.
	Lines map[string][]string
	// ScopeFlags are the flags that a printed command repeats.
	ScopeFlags string
	// Notices are warnings to display on standard error.
	Notices []string
}

// Detail returns everything that the record and the todos say about a plan.
func (e Engine) Detail(q scope.Request, name string) (*Detail, error) {
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	v, err := r.named(name)
	if err != nil {
		return nil, err
	}
	result := &Detail{
		Detail: api.Detail{
			PlanSummary: v.summary(), Dependencies: []api.Dependency{}, WaitedOnBy: []api.PlanName{},
			Steps: []api.Step{}, DetachedGroups: []api.DetachedGroup{}, DetachedSkips: []api.DetachedSkip{},
			Workspace: r.workspace(),
		},
		Shown: v.shown(), Lines: map[string][]string{}, ScopeFlags: r.listing.Flags(),
	}
	p := v.entry.Plan
	for _, row := range p.Rows {
		if row.Event == plan.EventReady {
			result.ReadyAt = stamp(row.At)
		}
	}
	if v.entry.Parked != nil {
		result.ParkedReason = v.entry.Parked.Reason
	}
	for _, d := range v.entry.Dependencies {
		result.Dependencies = append(result.Dependencies, dependency(d))
	}
	for i, found := range r.listing.Plans {
		other := r.entries[i]
		if found != v.found && found.InScope && other.Work != status.WorkFinished &&
			slices.ContainsFunc(other.Plan.DependsOn, func(d plan.Dependency) bool { return d.ID == p.ID }) {
			result.WaitedOnBy = append(result.WaitedOnBy, api.PlanName{ID: other.Plan.ID, Title: title(other.Plan, found.Within)})
		}
	}
	sections := p.Steps()
	for i, step := range v.entry.Report.Steps {
		for _, todo := range sections[i].Todos {
			result.Lines[todo.ID] = todo.Lines
		}
		one, err := v.step(sections[i], step)
		if err != nil {
			return nil, err
		}
		one.UnfinishedGate = r.unfinished(p.ID, step)
		result.Steps = append(result.Steps, one)
	}
	for _, group := range v.entry.Report.Detached {
		result.DetachedGroups = append(
			result.DetachedGroups,
			api.DetachedGroup{Step: group.Step, Title: group.Title, Rows: len(group.Rows)},
		)
	}
	for _, row := range v.entry.Report.DetachedSkips {
		result.DetachedSkips = append(
			result.DetachedSkips,
			api.DetachedSkip{Step: row.Step, Todo: row.Todo, Text: row.Text, Reason: row.Reason},
		)
	}
	result.Notices = r.warnings
	return result, nil
}

// unfinished returns the gate of the step that its newest log does not show as
// ended (GATE-16). A running one is shown for any step, and an interrupted one
// only while the step is being worked (STA-11).
func (r *reading) unfinished(planID string, step status.Step) *api.UnfinishedGate {
	log, err := gate.Newest(r.listing.Workspace.Logs(), planID, step.ID)
	if err != nil {
		r.warnings = append(r.warnings, "cannot read the gate log of a step: "+err.Error())
		return nil
	}
	if log.State != gate.LogStateRunning && (log.State != gate.LogStateInterrupted || step.State != status.StateWorking) {
		return nil
	}
	return &api.UnfinishedGate{
		State:   string(log.State),
		Started: stamp(log.Started),
		Log:     log.Path,
	}
}

func (v view) step(section plan.Section, step status.Step) (api.Step, error) {
	p := v.entry.Plan
	result := api.Step{
		ID: step.ID, Title: step.Title, Status: step.State.String(), AfterLanding: step.AfterLanding,
		Markers: markers(step), Todos: []api.Todo{}, Gates: []api.Gate{},
	}
	for _, todo := range section.Todos {
		one := api.Todo{ID: todo.ID, Text: todo.Text, State: todoStates[todo.State]}
		if todo.State == plan.StateSkipped {
			for _, row := range p.Rows {
				if row.Event == plan.EventSkip && row.Step == step.ID && row.Todo == todo.ID {
					one.Reason = row.Reason
				}
			}
		}
		result.Todos = append(result.Todos, one)
	}
	// While a run holds the plan, no view names an ack (RUN-2).
	if v.run == nil {
		result.Acks = []api.Ack{}
	}

	commands, err := step.Gate()
	if err != nil {
		var unreadable *status.Unreadable
		if !errors.As(err, &unreadable) {
			return result, err
		}
		message, line := problemsText(unreadable.Problems)
		result.Error = &api.Refusal{
			Code: api.CodeUnreadableBlock, Message: message, Path: v.found.Path, Line: line, Fix: v.check(),
		}
		return result, nil
	}
	for _, command := range commands {
		gate := gateOf(p.Rows, step.ID, command)
		gate.NotReusable = v.listing.Workspace.NotReusable(command.Repo)
		result.Gates = append(result.Gates, gate)
		// A repository with no directory makes the gate unknown to a close
		// (DIS-6).
		if _, err := v.listing.Workspace.GateDir(command.Repo, command.Dir); err != nil && result.Error == nil {
			if !errors.As(err, &result.Error) {
				return result, err
			}
		}
	}
	acks, err := step.Acks()
	if err != nil {
		return result, err
	}
	for _, ack := range acks {
		if v.run != nil {
			break
		}
		one := api.Ack{Name: ack.Name, Claim: ack.Claim, Given: ack.Given != nil}
		if ack.Given != nil {
			one.At, one.Channel = stamp(ack.Given.At), string(ack.Given.Channel)
		}
		result.Acks = append(result.Acks, one)
	}
	return result, nil
}

func markers(step status.Step) []api.Marker {
	result := []api.Marker{}
	if step.Blocked != nil {
		result = append(result, api.Marker{Kind: api.MarkerKindBlocked, Reason: step.Blocked.Reason})
	}
	if step.Reopened != nil {
		result = append(result, api.Marker{Kind: api.MarkerKindReopened, Reason: step.Reopened.Reason})
	}
	for _, row := range step.Ahead {
		result = append(result, api.Marker{
			Kind: api.MarkerKindStartedAhead, At: stamp(row.At), By: string(row.By), Via: row.Via,
			Todo: row.Todo, Steps: row.Steps, Plans: row.Plans,
		})
	}
	if len(step.OpenTodos) > 0 {
		result = append(result, api.Marker{Kind: api.MarkerKindOpenTodos})
	}
	for _, unbacked := range step.Unbacked {
		result = append(result, api.Marker{Kind: api.MarkerKindCloseNotBacked, Reason: joined(unbacked.Missing)})
	}
	return result
}

// gateOf returns a command with its latest result. The result is that of the
// step's own latest gate row, unless a later close or checked row of the step
// relied on a pass of the command, which can be another step's (STA-11).
func gateOf(rows []plan.Row, step string, command status.Command) api.Gate {
	result := api.Gate{Command: command.Run, Repo: command.Repo, Dir: command.Dir}
	runs := func(row plan.Row) bool {
		return row.Event == plan.EventGate && row.Run == command.Run && row.Repo == command.Repo && row.Dir == command.Dir
	}
	own, closing := -1, -1
	for i, row := range rows {
		switch {
		case row.Step != step:
		case runs(row):
			own = i
		case row.Event == plan.EventClose || row.Event == plan.EventChecked:
			closing = i
		}
	}
	latest := -1
	var reliedAt time.Time
	var reused bool
	if closing >= 0 {
		for _, relied := range rows[closing].Relied {
			if relied.Run != command.Run || relied.Repo != command.Repo || relied.Dir != command.Dir {
				continue
			}
			// A pass that no row above records is not shown: the close that
			// names it is not backed.
			for i, row := range rows[:closing] {
				if runs(row) && row.Step == relied.Step && row.At.Equal(relied.At) && row.Exit != nil && *row.Exit == 0 {
					latest, reliedAt, reused = i, relied.At, relied.Reused
				}
			}
		}
	}
	result.Reused = reused
	switch {
	case latest >= 0 && own <= closing:
		result.Latest = gateRun(rows[latest])
		if reused {
			result.Latest.Outcome, result.Latest.Seconds, result.Latest.At = api.OutcomeReused, 0, stamp(reliedAt)
		}
	case own >= 0:
		result.Latest = gateRun(rows[own])
	}
	return result
}

// gateRun is the run that a gate row records.
func gateRun(row plan.Row) *api.GateRun {
	run := &api.GateRun{
		Command: row.Run, Repo: row.Repo, Dir: row.Dir, Outcome: api.OutcomeFailed, Exit: row.Exit,
		Seconds: float64(row.Millis) / 1000, At: stamp(row.At),
	}
	switch {
	case row.Ended == plan.EndedTimedOut:
		run.Outcome = api.OutcomeTimedOut
	case row.Exit != nil && *row.Exit == 0:
		run.Outcome = api.OutcomePassed
	}
	return run
}
