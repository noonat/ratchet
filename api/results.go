package api

// ItemKind says what a result is about.
type ItemKind string

const (
	ItemKindTodo ItemKind = "todo"
	ItemKindStep ItemKind = "step"
	ItemKindPlan ItemKind = "plan"
)

// ItemState is the state of an item: State for a todo (FMT-6), Status for a
// step (STA-4), and the two values of STA-6 as their words for a plan.
type ItemState struct {
	// State is the state of a todo.
	State string `json:"state,omitempty"`
	// Status is the status of a step.
	Status string `json:"status,omitempty"`
	// Approval is the plan's approval state.
	Approval string `json:"approval,omitempty"`
	// Work is the plan's work state.
	Work string `json:"work,omitempty"`
}

// Result is what a command did to one thing that it was given (AGC-13).
type Result struct {
	// ID is the ID, plan name or path as given.
	ID string `json:"id"`
	// OK reports whether the operation succeeded for this item.
	OK bool `json:"ok"`
	// Kind identifies whether the result is for a plan, step, or todo.
	Kind ItemKind `json:"kind"`
	// Plan is the plan's path.
	Plan string `json:"plan"`
	// PlanID is the ID that plan init wrote.
	PlanID string `json:"plan_id,omitempty"`
	// Before describes the item's state before the operation, when available.
	Before *ItemState `json:"before,omitempty"`
	// After describes the item's state after the operation, when available.
	After *ItemState `json:"after,omitempty"`
	// Error explains why the operation failed for this item.
	Error *Refusal `json:"error,omitempty"`
	// Notes are what the text output adds about a change that succeeded.
	Notes []string `json:"notes,omitempty"`
	// Close is set for a step that was asked to close and whose gate was run.
	Close *Close `json:"close,omitempty"`
}

// Close is what a command that asked for a step to close did with its gate and
// its acks (AGC-3).
type Close struct {
	// Gates lists the gate results, including reused passes.
	Gates []GateRun `json:"gates"`
	// Acks lists the declared and given acknowledgments.
	Acks CloseAcks `json:"acks"`
	// Status is the step's status afterwards (STA-4).
	Status string `json:"status"`
}

// CloseAcks are the ack names a step declares, and those of them that are given.
type CloseAcks struct {
	// Declared lists the acknowledgments named by the step.
	Declared []string `json:"declared"`
	// Given lists the declared acknowledgments that have been given.
	Given []string `json:"given"`
}

// Results is what a command that changes plans prints.
type Results struct {
	// Results holds one result for each supplied item, in the order supplied.
	Results []Result `json:"results"`
	// Workspace is the path of the workspace file used by the command.
	Workspace string `json:"workspace,omitempty"`
}

// GateResult is the document of ratchet gate.
type GateResult struct {
	// Workspace is the path of the workspace file used by the command.
	Workspace string `json:"workspace,omitempty"`
	// Step is the ID of the step whose gate was run.
	Step string `json:"step"`
	// Passed says that every command passed, on files that stayed as they were.
	// It is true for a step with no gate command.
	Passed bool `json:"passed"`
	// Gates lists the results for the step's gate commands.
	Gates []GateRun `json:"gates"`
	// Error is why the command did not succeed: why its results are not in the
	// record, or else the gate's failure. A canceled gate has none of its own.
	Error *Refusal `json:"error,omitempty"`
}
