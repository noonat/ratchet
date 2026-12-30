package api

import "encoding/json"

// The documents that the views print with --json (AGC-13). They are apart from
// the types that Ratchet computes with, so that renaming a field there changes
// no output (STA-13). A field marked omitempty or omitzero is one that AGC-13
// gives as optional.

// Overview is what ratchet list prints.
type Overview struct {
	// Open counts the open plans, those that cannot be read included.
	Open int `json:"open"`
	// Hidden counts plans omitted from the overview.
	Hidden Hidden `json:"hidden"`
	// InProgress lists todos in progress in the displayed plans.
	InProgress []InProgress `json:"in_progress"`
	// Plans lists the plans in display order.
	Plans []PlanSummary `json:"plans"`
	// Workspace is the path of the workspace file used by the command.
	Workspace string `json:"workspace,omitempty"`
}

// Hidden counts the plans that the overview leaves out.
type Hidden struct {
	// Finished counts finished plans omitted from the overview.
	Finished int `json:"finished"`
	// Parked counts parked plans omitted from the overview.
	Parked int `json:"parked"`
	// Filtered is those that --group or --priority leaves out.
	Filtered int `json:"filtered,omitempty"`
}

// InProgress is a todo in progress in a plan that the overview shows.
type InProgress struct {
	// Plan is the displayed name of the plan containing the todo.
	Plan string `json:"plan"`
	// Step is the ID of the step containing the todo.
	Step string `json:"step"`
	// StepTitle is the title of that step.
	StepTitle string `json:"step_title"`
	// Todo is the ID of the todo.
	Todo string `json:"todo"`
	// Text is the text of the todo.
	Text string `json:"text"`
}

// PlanSummary is one plan of the overview. One that cannot be read holds Path
// and Error, and no PlanFacts.
type PlanSummary struct {
	// Path is the displayed path of the plan file, relative to the scope when
	// possible.
	Path string `json:"path"`
	// Error reports why the plan could not be read.
	Error *Refusal `json:"error,omitempty"`
	// PlanFacts holds the summary fields for a readable plan.
	*PlanFacts
}

// PlanFacts is what a readable plan's summary holds beside its path.
type PlanFacts struct {
	// ID is the plan's ID.
	ID string `json:"id"`
	// Title is the plan's title.
	Title string `json:"title"`
	// Priority is the plan's configured priority, if set.
	Priority string `json:"priority,omitempty"`
	// Group is the plan's configured group, if set.
	Group string `json:"group,omitempty"`
	// Approval is the plan's approval state.
	Approval string `json:"approval"`
	// Work is the plan's work state.
	Work string `json:"work"`
	// StepCounts counts closed steps and all steps.
	StepCounts StepCounts `json:"step_counts"`
	// WaitingOn lists unmet dependencies.
	WaitingOn []Dependency `json:"waiting_on"`
	// ReadyToLand reports whether the plan meets the conditions in ORD-6.
	ReadyToLand bool `json:"ready_to_land"`
	// Warnings lists findings shown in the overview.
	Warnings []Warning `json:"warnings"`
	// Blocked counts blocked steps.
	Blocked int `json:"blocked"`
	// StartedAhead counts steps started before an earlier step closed.
	StartedAhead int `json:"started_ahead"`
	// Detached counts distinct missing step IDs named by record rows.
	Detached int `json:"detached"`
	// Run describes the local run holding the plan, if any.
	Run *Run `json:"run,omitempty"`
}

// StepCounts counts a plan's steps.
type StepCounts struct {
	// Closed counts closed steps.
	Closed int `json:"closed"`
	// Total counts all steps.
	Total int `json:"total"`
}

// Dependency is an entry of depends_on. ID, Title, Closed and BeforeLanding are
// those of the plan it names, and are left out when it names none.
type Dependency struct {
	// Entry is the text of the entry in depends_on.
	Entry string `json:"entry"`
	// Met reports whether the dependency permits work to proceed.
	Met bool `json:"met"`
	// ParkedReason explains why the dependency is parked, if it is.
	ParkedReason string `json:"parked_reason,omitempty"`
	// Reason says why a dependency that is not parked is not met where the counts
	// would not, and then there are none.
	Reason string `json:"reason,omitempty"`
	// ID is the ID of the plan named by Entry, when resolved.
	ID string `json:"id,omitempty"`
	// Title is the title of the plan named by Entry, when resolved.
	Title *string `json:"title,omitempty"`
	// Closed counts the dependency's closed steps before landing, when known.
	Closed *int `json:"closed,omitempty"`
	// BeforeLanding is the number of the dependency's steps required before
	// landing, when known.
	BeforeLanding *int `json:"before_landing,omitempty"`
}

// Warning is a problem that a listing reports about a plan without failing.
type Warning struct {
	// Code is the finding's (AGC-22), or title-missing (FMT-3).
	Code FindingCode `json:"code"`
	// Message describes the problem in terms the caller can display.
	Message string `json:"message"`
	// Line is the file line where the problem occurs, when known.
	Line int `json:"line,omitempty"`
}

// Run is a run that holds a plan. A run that has just taken the lock may not
// have written its process ID or its start time (RUN-2).
type Run struct {
	// PID is the process ID recorded by the run, when available.
	PID *int `json:"pid,omitempty"`
	// Started is the recorded start time, when available.
	Started string `json:"started,omitempty"`
}

// Detail is what ratchet list prints for one plan.
type Detail struct {
	// PlanSummary holds the same plan information as the overview.
	PlanSummary
	// ReadyAt is the time of the latest ready row.
	ReadyAt string `json:"ready_at,omitempty"`
	// ParkedReason is that of the park row, for a parked plan.
	ParkedReason string `json:"parked_reason,omitempty"`
	// Dependencies lists all dependencies, including those already met.
	Dependencies []Dependency `json:"dependencies"`
	// WaitedOnBy lists the plans that depend on this plan.
	WaitedOnBy []PlanName `json:"waited_on_by"`
	// Steps lists the plan's steps in plan order.
	Steps []Step `json:"steps"`
	// DetachedGroups groups record rows by missing step ID.
	DetachedGroups []DetachedGroup `json:"detached_groups"`
	// DetachedSkips lists skip rows for missing todos in steps that still
	// exist.
	DetachedSkips []DetachedSkip `json:"detached_skips"`
	// Workspace is the path of the workspace file used by the command.
	Workspace string `json:"workspace,omitempty"`
}

// PlanName names a plan.
type PlanName struct {
	// ID is the plan's ID.
	ID string `json:"id"`
	// Title is the plan's title.
	Title string `json:"title"`
}

// Step is one step of the detail view.
type Step struct {
	// ID is the step's ID.
	ID string `json:"id"`
	// Title is the step's title.
	Title string `json:"title"`
	// Status is the step's current status (STA-4).
	Status string `json:"status"`
	// Markers are STA-4's and STA-14's.
	Markers []Marker `json:"markers"`
	// AfterLanding reports whether the step is marked after-landing.
	AfterLanding bool `json:"after_landing"`
	// Todos lists the step's checkboxes in plan order.
	Todos []Todo `json:"todos"`
	// Gates lists the step's gate commands in execution order.
	Gates []Gate `json:"gates"`
	// Acks is nil while a run holds the plan, and the field is then left out.
	Acks []Ack `json:"acks,omitzero"`
	// UnfinishedGate describes a gate run without a closing log entry, when
	// present.
	UnfinishedGate *UnfinishedGate `json:"unfinished_gate,omitempty"`
	// Error says why the step's gate is unknown (FMT-10, DIS-6).
	Error *Refusal `json:"error,omitempty"`
}

const (
	MarkerKindBlocked        MarkerKind = "blocked"
	MarkerKindReopened       MarkerKind = "reopened"
	MarkerKindStartedAhead   MarkerKind = "started-ahead"
	MarkerKindOpenTodos      MarkerKind = "open-todos"
	MarkerKindCloseNotBacked MarkerKind = "close-not-backed"
)

// MarkerKind names a marker.
type MarkerKind string

// Marker is something about a step beside its status. One of a step started
// ahead also holds the fields of its out_of_order row.
type Marker struct {
	// Kind identifies the condition reported by the marker.
	Kind MarkerKind `json:"kind"`
	// Reason is the explanation recorded for the marker, when present.
	Reason string `json:"reason,omitempty"`
	// At is the time of the corresponding record event, when present.
	At string `json:"at,omitempty"`
	// By identifies the actor named in the record event.
	By string `json:"by,omitempty"`
	// Via records how the command was issued.
	Via string `json:"via,omitempty"`
	// Todo is the ID of the todo named by the event.
	Todo string `json:"todo,omitempty"`
	// Steps lists the earlier steps named in the out_of_order record.
	Steps []string `json:"steps,omitzero"`
	// Plans lists the unmet plans named in the out_of_order record.
	Plans []string `json:"plans,omitzero"`
}

// Todo is one checkbox of a step.
type Todo struct {
	// ID is the todo's ID.
	ID string `json:"id"`
	// Text is the text of the checkbox.
	Text string `json:"text"`
	// State is the checkbox state (FMT-6).
	State string `json:"state"`
	// Reason is that of a skipped todo's skip row.
	Reason string `json:"reason,omitempty"`
}

// Gate is one command of a step's gate.
type Gate struct {
	// Command is the command to run.
	Command string `json:"command"`
	// Repo is the repository named by the gate.
	Repo string `json:"repo"`
	// Dir is the directory relative to the repository root.
	Dir string `json:"dir"`
	// Latest is the run that gave its latest result, and nil when it has none.
	Latest *GateRun `json:"latest,omitempty"`
	// Reused is set when the step's latest close or checked row reused it.
	Reused bool `json:"reused"`
	// NotReusable says why its passes are never reused (DIS-6).
	NotReusable string `json:"not_reusable,omitempty"`
}

// GateRun is one run of a gate command.
type GateRun struct {
	// Command is the command for this result.
	Command string `json:"command"`
	// Repo is the repository named by the gate.
	Repo string `json:"repo"`
	// Dir is the recorded directory relative to the repository root.
	Dir string `json:"dir"`
	// Outcome reports how the command ended or why it was skipped.
	Outcome Outcome `json:"outcome"`
	// Exit is the exit status, when the command exited on its own.
	Exit *int `json:"exit,omitempty"`
	// Signal names the signal that ended the group's shell, when present.
	Signal string `json:"signal,omitempty"`
	// Error describes a failure in running the command, when present.
	Error string `json:"error,omitempty"`
	// Seconds is the run duration and is zero for reuse or a skipped command.
	Seconds float64 `json:"seconds"`
	// At is when the run was recorded, or the original time for a reused pass.
	At string `json:"at,omitempty"`
	// Log is the path of the run log, when available.
	Log string `json:"log,omitempty"`
	// LogError says why the log is incomplete.
	LogError string `json:"log_error,omitempty"`
}

// Outcome is how a gate run ended.
type Outcome string

const (
	OutcomePassed   Outcome = "passed"
	OutcomeFailed   Outcome = "failed"
	OutcomeTimedOut Outcome = "timed-out"
	OutcomeCanceled Outcome = "canceled"
	OutcomeReused   Outcome = "reused"
	OutcomeNotRun   Outcome = "not-run"
)

// Ack is an ack that a step declares.
type Ack struct {
	// Name is the acknowledgment name declared by the step.
	Name string `json:"name"`
	// Claim is the declaration's description of what is being acknowledged.
	Claim string `json:"claim,omitempty"`
	// Given reports whether the acknowledgment has been given.
	Given bool `json:"given"`
	// At is the time of the acknowledgment, when given.
	At string `json:"at,omitempty"`
	// Channel records how the acknowledgment was given.
	Channel string `json:"channel,omitempty"`
}

// UnfinishedGate is a gate log with no closing line (GATE-16).
type UnfinishedGate struct {
	// State reports whether the gate is running or interrupted.
	State string `json:"state"`
	// Started is the start time from the gate log.
	Started string `json:"started"`
	// Log is the path of the gate log.
	Log string `json:"log"`
}

// DetachedGroup is the rows that name one step ID that no step has (STA-5).
type DetachedGroup struct {
	// Step is the missing step's ID.
	Step string `json:"step"`
	// Title is the step title recorded for that ID.
	Title string `json:"title"`
	// Rows counts record rows that refer to the missing step.
	Rows int `json:"rows"`
}

// DetachedSkip is a skip row whose step is there and whose todo is not.
type DetachedSkip struct {
	// Step is the ID of the step named by the skip row.
	Step string `json:"step"`
	// Todo is the ID of the missing todo.
	Todo string `json:"todo"`
	// Text is the todo text recorded when the skip was written.
	Text string `json:"text"`
	// Reason is the reason given for the skip.
	Reason string `json:"reason"`
}

// Log is what ratchet log prints.
type Log struct {
	// Rows lists the rows in record order.
	Rows []Row `json:"rows"`
	// Workspace is the path of the workspace file used by the command.
	Workspace string `json:"workspace,omitempty"`
}

// Row is one row of the record, with the fields that the record holds for it
// (STA-2). It is the one place a JSON output holds null.
type Row struct {
	// N is its position in the record, from 1.
	N int `json:"n"`
	// StepTitle is the step's title, for a row that names a step.
	StepTitle string `json:"step_title,omitempty"`

	// At is the event time.
	At string `json:"at"`
	// Event names the event stored in the row.
	Event string `json:"event"`
	// By identifies the actor who caused the event.
	By string `json:"by"`
	// Via records how the command was issued, when present.
	Via string `json:"via,omitempty"`
	// Step is the ID of the step the row concerns.
	Step string `json:"step,omitempty"`
	// Title is the step title recorded when the event was written.
	Title string `json:"title,omitempty"`
	// Contract identifies the gate contract recorded by the event.
	Contract string `json:"contract,omitempty"`
	// Text holds the event's recorded text, when present.
	Text string `json:"text,omitempty"`
	// Trees holds the tree fingerprints by repository, when recorded.
	Trees map[string]*string `json:"trees,omitzero"`
	// Before holds repository fingerprints from before the gate ran.
	Before map[string]*string `json:"before,omitzero"`
	// After holds repository fingerprints from after the gate ran.
	After map[string]*string `json:"after,omitzero"`
	// Run is the shell command recorded by the event.
	Run string `json:"run,omitempty"`
	// Repo is the repository named by the event.
	Repo string `json:"repo,omitempty"`
	// Dir is the command's directory as recorded in the event.
	Dir string `json:"dir,omitempty"`
	// Exit is the number, or null for a command that did not exit on its own.
	Exit json.RawMessage `json:"exit,omitempty"`
	// Ended describes how a command ended when it has no exit status.
	Ended string `json:"ended,omitempty"`
	// Millis is the command's elapsed time in milliseconds.
	Millis *int64 `json:"ms,omitempty"`
	// Relied lists the gate passes the event relied on.
	Relied []Relied `json:"relied,omitzero"`
	// Acks lists the acknowledgments counted by the event.
	Acks []string `json:"acks,omitzero"`
	// Ack is the name of the acknowledgment given by the event.
	Ack string `json:"ack,omitempty"`
	// Channel records how that acknowledgment was given.
	Channel string `json:"channel,omitempty"`
	// Reason is the reason recorded for the event, when present.
	Reason string `json:"reason,omitempty"`
	// Note holds the event's optional note.
	Note string `json:"note,omitempty"`
	// Todo is the ID of the todo the event concerns.
	Todo string `json:"todo,omitempty"`
	// Kind classifies the event where its record format includes a kind.
	Kind string `json:"kind,omitempty"`
	// Steps lists the step IDs named by the event.
	Steps []string `json:"steps,omitzero"`
	// Plans lists the plan references named by the event.
	Plans []string `json:"plans,omitzero"`
}

// Relied is a gate pass that a close relied on.
type Relied struct {
	// Run is the shell command that passed.
	Run string `json:"run"`
	// Repo is the repository named by the gate pass.
	Repo string `json:"repo"`
	// Dir is the directory used for the gate pass.
	Dir string `json:"dir"`
	// Step is the ID of the step whose gate produced the pass.
	Step string `json:"step"`
	// At is when the gate pass was recorded.
	At string `json:"at"`
	// Reused reports whether the close reused an earlier pass.
	Reused bool `json:"reused"`
}

// Finding is one problem that ratchet check reports (AGC-22).
type Finding struct {
	// Path is the path of the file with the finding.
	Path string `json:"path"`
	// Line is left out when the finding is about the whole file.
	Line int `json:"line,omitempty"`
	// Code classifies the finding.
	Code FindingCode `json:"code"`
	// Message describes the finding in terms the caller can display.
	Message string `json:"message"`
}

// Findings is the document of ratchet check.
type Findings struct {
	// Findings lists the findings reported by the check.
	Findings []Finding `json:"findings"`
}
