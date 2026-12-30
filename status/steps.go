package status

import (
	"slices"

	"github.com/noonat/ratchet/plan"
)

// State is a step's status (STA-4).
type State int

const (
	// StateOpen means the step has no work recorded yet.
	StateOpen State = iota + 1
	// StateWorking means work has started and the step remains open.
	StateWorking
	// StateWaitingForAcks means the gate has passed and acknowledgments remain.
	StateWaitingForAcks
	// StateClosed means a backed close applies to the step.
	StateClosed
)

// stateNames are what JSON writes.
var stateNames = map[State]string{StateOpen: "open", StateWorking: "working", StateWaitingForAcks: "waiting-for-acks", StateClosed: "closed"}

func (s State) String() string { return stateNames[s] }

// Ack is an ack that a step declares.
type Ack struct {
	// Ack is the acknowledgment declared in the step block.
	plan.Ack
	// Given is the row that gave it and counts, or nil.
	Given *plan.Row
}

// Unbacked is a close or checked row that is not backed (STA-14).
type Unbacked struct {
	// Row is the close or checked row whose evidence was incomplete.
	Row plan.Row
	// Missing says each part that is missing.
	Missing []string
}

// Step is the status of a step and its markers (STA-4).
type Step struct {
	// ID identifies the step in the plan and record.
	ID string
	// Title is the text of the step's current heading.
	Title string
	// Line is the line of the step's heading.
	Line int
	// State is the status derived from the todos and record.
	State State
	// AfterLanding is false when the step's block cannot be read.
	AfterLanding bool
	// CheckedCounts is set when the step's latest checked row counts, which is
	// when no reopen or failed gate row follows it. A reopen is refused on a
	// step that is neither closed nor has one (STA-4). The row need not be
	// backed.
	CheckedCounts bool

	// Blocked is the block row that applies, or nil.
	Blocked *plan.Row
	// Reopened is the reopen row that applies, or nil.
	Reopened *plan.Row
	// Ahead are the out_of_order rows of the step with a step or plan that is
	// still not closed or not met.
	Ahead []plan.Row
	// OpenTodos are those of a closed step that are open or in progress.
	OpenTodos []plan.Todo
	// Unbacked are the close and checked rows to report. There are none once a
	// later close is backed.
	Unbacked []Unbacked

	// gate and acks are read through Gate and Acks, which return why they are
	// unknown.
	gate    []Command
	acks    []Ack
	unknown error
}

// Gate returns the step's commands, or why they are unknown (GATE-1).
func (s Step) Gate() ([]Command, error) { return s.gate, s.unknown }

// Acks returns the acks the step declares, or why they are unknown.
func (s Step) Acks() ([]Ack, error) { return s.acks, s.unknown }

// Detached is the rows that name one step ID that no step has (STA-5).
type Detached struct {
	// Step is the step ID referenced by the rows.
	Step string
	// Title is the title from the latest row.
	Title string
	// Rows holds the detached step's rows in file order.
	Rows []plan.Row
}

// Report is the status of a plan's steps.
type Report struct {
	// Steps are in the order of the file.
	Steps []Step
	// Detached are in the order of each one's first row.
	Detached []Detached
	// DetachedSkips are the skip rows of current steps whose todo is gone
	// (FMT-7). Those of a detached step are in its group.
	DetachedSkips []plan.Row
}

// stepReport computes the status of each step of a plan. met holds the IDs of
// the plans that meet a dependency, which the markers of a step started ahead
// read, and a plan that is not in it counts as not met. A plan with an error has
// no status: a row that could not be read can be the reopen of a close. A
// caller outside the package calls Set, which cannot leave met out.
func stepReport(p *plan.Plan, met map[string]bool) (*Report, error) {
	report, err := readSteps(p)
	if err != nil {
		return nil, err
	}
	report.markAhead(p.Rows, met)
	return report, nil
}

// readSteps is stepReport without the markers of the steps started ahead, which need
// the status of other plans.
func readSteps(p *plan.Plan) (*Report, error) {
	switch {
	case !p.IsPlan:
		return nil, errNotAPlan
	case len(p.Errors) > 0:
		return nil, &Unreadable{Problems: p.Errors}
	}
	report := &Report{}
	steps := map[string]struct{}{}
	todos := map[string]struct{}{}
	for _, section := range p.Steps() {
		step := stepStatus(p, section)
		report.Steps = append(report.Steps, step)
		steps[step.ID] = struct{}{}
		for _, todo := range section.Todos {
			todos[todo.ID] = struct{}{}
		}
	}

	groups := map[string]int{}
	for _, row := range p.Rows {
		_, current := steps[row.Step]
		switch {
		case !row.Event.OfStep():
		case current:
			if _, exists := todos[row.Todo]; row.Event == plan.EventSkip && !exists {
				report.DetachedSkips = append(report.DetachedSkips, row)
			}
		default:
			i, found := groups[row.Step]
			if !found {
				i = len(report.Detached)
				groups[row.Step] = i
				report.Detached = append(report.Detached, Detached{Step: row.Step})
			}
			report.Detached[i].Title = row.Title
			report.Detached[i].Rows = append(report.Detached[i].Rows, row)
		}
	}
	return report, nil
}

// markAhead gives each step its out_of_order rows that still skip something.
func (r *Report) markAhead(rows []plan.Row, met map[string]bool) {
	closed := map[string]struct{}{}
	for _, step := range r.Steps {
		if step.State == StateClosed {
			closed[step.ID] = struct{}{}
		}
	}
	unmet := func(row plan.Row) bool {
		return slices.ContainsFunc(row.Steps, func(id string) bool {
			_, found := closed[id]
			return !found
		}) ||
			slices.ContainsFunc(row.Plans, func(id string) bool { return !met[id] })
	}
	for i := range r.Steps {
		step := &r.Steps[i]
		for _, row := range rows {
			if row.Event == plan.EventOutOfOrder && row.Step == step.ID && unmet(row) {
				step.Ahead = append(step.Ahead, row)
			}
		}
	}
}

// stepStatus computes all of a step's status but whether it is started ahead.
func stepStatus(p *plan.Plan, section plan.Section) Step {
	step := Step{ID: section.ID, Title: section.Title, Line: section.Line}
	rows := p.Rows
	step.gate, step.unknown = Gate(p, section)
	if step.unknown == nil {
		block, _ := p.Block(section)
		step.AfterLanding = block.AfterLanding
		for _, ack := range block.Acks {
			step.acks = append(step.acks, Ack{Ack: ack, Given: given(rows, step.ID, ack.Name)})
		}
	}

	// latest is the index of the step's last row of one of the events, or -1.
	latest := func(events ...plan.Event) int {
		for i, row := range slices.Backward(rows) {
			if row.Step == step.ID && slices.Contains(events, row.Event) {
				return i
			}
		}
		return -1
	}
	closing, checked, reopen := latest(plan.EventClose), latest(plan.EventChecked), latest(plan.EventReopen)
	step.CheckedCounts = checked > voided(rows, step.ID)

	// The rows are read from the last, so that a backed close is found before
	// the rows that it makes moot. proven is the index of that close, or -1.
	proven := -1
	for i, row := range slices.Backward(rows) {
		if row.Step != step.ID || row.Event != plan.EventClose && row.Event != plan.EventChecked || proven >= 0 {
			continue
		}
		parts := missing(rows, i)
		if len(parts) > 0 {
			step.Unbacked = append(step.Unbacked, Unbacked{Row: row, Missing: parts})
		} else if row.Event == plan.EventClose {
			proven = i
		}
	}
	slices.Reverse(step.Unbacked)

	// A close that proves nothing removes neither marker.
	if block := latest(plan.EventBlock); block > max(latest(plan.EventUnblock), proven) {
		step.Blocked = &rows[block]
	}
	if reopen > proven {
		step.Reopened = &rows[reopen]
	}

	switch {
	case closing >= 0 && reopen < closing && len(missing(rows, closing)) == 0:
		step.State = StateClosed
		for _, todo := range section.Todos {
			if todo.State == plan.StateOpen || todo.State == plan.StateInProgress {
				step.OpenTodos = append(step.OpenTodos, todo)
			}
		}
	case waits(rows, section, step, checked):
		step.State = StateWaitingForAcks
	case named(rows, step.ID) || slices.ContainsFunc(section.Todos, func(t plan.Todo) bool {
		return t.State == plan.StateInProgress || t.State == plan.StateDone
	}):
		step.State = StateWorking
	default:
		step.State = StateOpen
	}
	return step
}

// named reports a step that a row names.
func named(rows []plan.Row, step string) bool {
	return slices.ContainsFunc(rows, func(r plan.Row) bool { return r.Step == step })
}

// waits reports a step that is waiting for acks (STA-4). checked is the index
// of its latest checked row, or -1.
func waits(rows []plan.Row, section plan.Section, step Step, checked int) bool {
	unfinished := func(t plan.Todo) bool { return t.State != plan.StateDone && t.State != plan.StateSkipped }
	switch {
	case slices.ContainsFunc(section.Todos, unfinished):
		return false
	case !step.CheckedCounts || len(missing(rows, checked)) > 0:
		return false
	}
	for _, command := range step.gate {
		if !slices.ContainsFunc(rows[checked].Relied, func(r plan.Relied) bool {
			return r.Run == command.Run && r.Repo == command.Repo && r.Dir == command.Dir
		}) {
			return false
		}
	}
	// A step whose gate is unknown has no acks here, so it is never waiting.
	return slices.ContainsFunc(step.acks, func(a Ack) bool { return a.Given == nil })
}
