package status

import (
	"slices"

	"github.com/noonat/ratchet/plan"
)

// Approval is how a plan's text stands to what was approved (STA-6).
type Approval int

const (
	// ApprovalUnknown is that of a plan with an error. It is the zero value, so
	// that an approval nobody computed is never read as draft or as ready.
	ApprovalUnknown Approval = iota
	// ApprovalDraft means the plan has no current ready row.
	ApprovalDraft
	// ApprovalChangedSinceReady means the contract hash differs from the ready row.
	ApprovalChangedSinceReady
	// ApprovalEditedSinceReady means the text hash differs while the contract hash still matches.
	ApprovalEditedSinceReady
	// ApprovalReady means both hashes match the ready row.
	ApprovalReady
)

var approvalNames = [...]string{ApprovalUnknown: "unknown", ApprovalDraft: "draft", ApprovalChangedSinceReady: "changed since ready", ApprovalEditedSinceReady: "edited since ready", ApprovalReady: "ready"}

func (a Approval) String() string { return approvalNames[a] }

// Work is how far a plan's work has come (STA-6).
type Work int

const (
	// WorkParked means the latest park row still applies.
	WorkParked Work = iota + 1
	// WorkFinished means all of the plan's steps are closed.
	WorkFinished
	// WorkStarted means work has started and steps remain open.
	WorkStarted
	// WorkNotStarted means no step has started.
	WorkNotStarted
)

var workNames = [...]string{WorkParked: "parked", WorkFinished: "finished", WorkStarted: "started", WorkNotStarted: "not started"}

func (w Work) String() string { return workNames[w] }

// approval reads the latest ready or unready row, and compares the hashes of a
// ready row with those of the plan now.
func approval(rows []plan.Row, now Hashes) Approval {
	for _, row := range slices.Backward(rows) {
		switch {
		case row.Event == plan.EventUnready:
			return ApprovalDraft
		case row.Event != plan.EventReady:
		case row.Contract != now.Contract:
			return ApprovalChangedSinceReady
		case row.Text != now.Text:
			return ApprovalEditedSinceReady
		default:
			return ApprovalReady
		}
	}
	return ApprovalDraft
}

// work returns the plan's work, and the park row when it is parked.
func work(p *plan.Plan, report *Report) (Work, *plan.Row) {
	for _, row := range slices.Backward(p.Rows) {
		if row.Event == plan.EventUnpark {
			break
		}
		if row.Event == plan.EventPark {
			return WorkParked, &row
		}
	}
	unclosed := func(s Step) bool { return s.State != StateClosed }
	touched := func(s plan.Section) bool {
		return slices.ContainsFunc(s.Todos, func(t plan.Todo) bool { return t.State != plan.StateOpen })
	}
	switch {
	case len(report.Steps) > 0 && !slices.ContainsFunc(report.Steps, unclosed):
		return WorkFinished, nil
	case slices.ContainsFunc(p.Steps(), touched),
		slices.ContainsFunc(p.Rows, func(r plan.Row) bool { return r.Event.OfStep() }):
		return WorkStarted, nil
	}
	return WorkNotStarted, nil
}

// landing counts the steps above the first after-landing one, and reports
// whether all of them are closed. A step whose block cannot be read is not
// known to be after-landing, and is counted.
func landing(steps []Step) (ready bool, closed, before int) {
	for _, step := range steps {
		if step.AfterLanding {
			break
		}
		before++
		if step.State == StateClosed {
			closed++
		}
	}
	return len(steps) > 0 && closed == before, closed, before
}
