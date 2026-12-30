// Package api holds the types of Ratchet's JSON output (AGC-13), which the
// command line and callers of the engine share (ENG-2).
package api

// Code names the kind of a refusal (AGC-10). A code is never renamed or reused.
type Code string

const (
	// CodeUsage is a command-line mistake.
	CodeUsage Code = "usage"
	// CodeNoSuchPath is a file or folder named by the caller that is not there,
	// or is not of the kind expected.
	CodeNoSuchPath Code = "no-such-path"
	// CodeIO is a file that cannot be read, or not written as asked.
	CodeIO Code = "io"
	// CodeUnmappedRepo is a gate that has no directory to run in.
	CodeUnmappedRepo Code = "unmapped-repo"
	// CodeNoScope is a command with no set of plans to act on (DIS-1).
	CodeNoScope Code = "no-scope"
	// CodeNotAPlan is a file named as a plan that is not one.
	CodeNotAPlan Code = "not-a-plan"
	// CodeNoMatch is a plan name that no plan in the scope has.
	CodeNoMatch Code = "no-match"
	// CodeAmbiguous is a name that more than one plan has.
	CodeAmbiguous Code = "ambiguous"
	// CodeUnreadablePlan is a plan that cannot be read (FMT-10).
	CodeUnreadablePlan Code = "unreadable-plan"
	// CodeUnreadableBlock is a step block that cannot be read.
	CodeUnreadableBlock Code = "unreadable-block"
	// CodeDuplicatePlanID is a plan whose ID another file has (ID-2).
	CodeDuplicatePlanID Code = "duplicate-plan-id"
	// CodeBadSettings is a settings file that is refused whole (DIS-4).
	CodeBadSettings Code = "bad-settings"
	// CodeSettingsTracked is a change to a settings file tracked by git.
	CodeSettingsTracked Code = "settings-tracked"
	// CodeIDChanged is a target that is gone, or that can no longer be changed
	// as asked.
	CodeIDChanged Code = "id-changed"
	// CodeHasID is adding an ID to a file that has one.
	CodeHasID Code = "has-id"
	// CodeUnknownID is an ID that no item has (ID-6).
	CodeUnknownID Code = "unknown-id"
	// CodeWrongKind is a step's ID where a todo's belongs, or the reverse.
	CodeWrongKind Code = "wrong-kind"
	// CodeOutOfOrder is a start ahead of a step that is not closed (ORD-1).
	CodeOutOfOrder Code = "out-of-order"
	// CodeWaiting is a start in a plan with a dependency not met (ORD-9).
	CodeWaiting Code = "waiting"
	// CodeParked is a change to the work of a parked plan (STA-7).
	CodeParked Code = "parked"
	// CodeTodoFinished is starting or finishing a todo that is closed (FMT-8).
	CodeTodoFinished Code = "todo-finished"
	// CodeTodoNotStarted is finishing an open todo.
	CodeTodoNotStarted Code = "todo-not-started"
	// CodeSkipDone is skipping a done todo (FMT-7).
	CodeSkipDone Code = "skip-done"
	// CodeStepClosed is a change to a closed step (STA-4).
	CodeStepClosed Code = "step-closed"
	// CodeReasonRequired is a command that needs a reason and was given none.
	CodeReasonRequired Code = "reason-required"
	// CodePlanHasFindings is a ready mark of a plan with a finding that makes
	// what it approves unreliable (STA-9).
	CodePlanHasFindings Code = "plan-has-findings"
	// CodeGateOnTodo is ratchet gate with the ID of a todo (GATE-6).
	CodeGateOnTodo Code = "gate-on-todo"
	// CodeGateFailed is a gate with a command that failed, or with files that
	// changed while it ran (GATE-2).
	CodeGateFailed Code = "gate-failed"
	// CodeGateEdited is a close whose step was changed while its gate ran
	// (CON-6).
	CodeGateEdited Code = "gate-edited"
	// CodeOpenTodos is a close of a step with a todo that was not started
	// (AGC-3).
	CodeOpenTodos Code = "open-todos"
	// CodeStepAlone is a step given to done with other IDs (AGC-2).
	CodeStepAlone Code = "step-alone"
	// CodeUnknownMark is a close of a step with a line that looks like a todo and
	// is not one (FMT-6).
	CodeUnknownMark Code = "unknown-mark"
	// CodeHeldByRun is a close of a step of a plan that a run holds (RUN-2).
	CodeHeldByRun Code = "held-by-run"
	// CodeRunActive is a second run on a plan already held by a run.
	CodeRunActive Code = "run-active"
	// CodeNotReopenable is a reopen of a step that is neither closed nor
	// waiting for acks (STA-4).
	CodeNotReopenable Code = "not-reopenable"
	// CodeAckTooEarly is an ack on a step that is not waiting for acks (GATE-5).
	CodeAckTooEarly Code = "ack-too-early"
	// CodeUndeclaredAck is an ack that the step does not declare (GATE-5).
	CodeUndeclaredAck Code = "undeclared-ack"
	// CodeNotAllowed is what the caller may not do, such as an agent's ack while
	// a run holds the plan (RUN-2).
	CodeNotAllowed Code = "not-allowed"
)

// Refusal says why Ratchet did not do what was asked, and how to fix it. It is
// an error, and a caller branches on Code, never on Message.
type Refusal struct {
	// Code identifies the reason the command was refused.
	Code Code `json:"code"`
	// Message explains the refusal to the caller.
	Message string `json:"message"`
	// Fix holds complete commands, to run in order.
	Fix []string `json:"fix,omitempty"`
	// Items are what Message names.
	Items []Item `json:"items,omitempty"`
	// Path is the file the refusal refers to, when known.
	Path string `json:"path,omitempty"`
	// Line is the line of Path the refusal refers to, when known.
	Line int `json:"line,omitempty"`
	// Change is the text for the user to commit (DIS-7).
	Change string `json:"change,omitempty"`
}

// Item is one thing a refusal names, such as a match of an ambiguous name or an
// open todo.
type Item struct {
	// ID identifies the named plan, step, or todo.
	ID string `json:"id,omitempty"`
	// Title is the title of the named item, when available.
	Title string `json:"title,omitempty"`
	// Path is the path of the named plan, when available.
	Path string `json:"path,omitempty"`
	// Count is nil when the item has no count, because 0 is a count.
	Count *int `json:"count,omitempty"`
}

// Error returns the message alone. The command line prints the rest.
func (r *Refusal) Error() string {
	return r.Message
}

// ErrorDocument is what a command prints with --json when a refusal stops it.
type ErrorDocument struct {
	// Error is the refusal that stopped the command.
	Error *Refusal `json:"error"`
}
