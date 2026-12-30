package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// Append is a command that appends a row to a plan's record.
type Append struct {
	// Event selects the kind of row to append.
	Event plan.Event
	// Target is the plan, by any name of DIS-3, or the ID of the step.
	Target string
	// Reason is the row's reason or note.
	Reason string
	// Caller identifies who is requesting the change.
	Caller Caller
}

// appendRule is what one event of Append takes and refuses.
type appendRule struct {
	// ofStep is set for an event whose target is a step.
	ofStep bool
	// needsReason is set for an event that is refused without one.
	needsReason bool
	// work is set for a change to a plan's work, which a park refuses (STA-7).
	work bool
}

var appendRules = map[plan.Event]appendRule{
	plan.EventReady:   {},
	plan.EventUnready: {},
	plan.EventPark:    {needsReason: true},
	plan.EventUnpark:  {},
	plan.EventBlock:   {ofStep: true, needsReason: true, work: true},
	plan.EventUnblock: {ofStep: true, work: true},
	plan.EventReopen:  {ofStep: true, needsReason: true, work: true},
}

// appending is one Append and the plan that it is for.
type appending struct {
	engine  Engine
	command Append
	rule    appendRule
	reading *reading
	// index is the plan's in the reading, and step the ID of the step for an
	// event of one.
	index int
	step  string
}

// appended is what Append does to one content of the plan's file.
type appended struct {
	result    api.Result
	unchanged bool
	content   []byte
}

// Append appends the row of one event to a plan's record. A ready row holds the
// plan's two hashes (STA-9). What stops the command before the plan is written
// is returned as an error, and what the plan or the step is refused for as it
// is under the lock is the error of the result. An unblock of a step that is
// not blocked and an unpark of a plan that is not parked write nothing (FMT-8).
func (e Engine) Append(ctx context.Context, q scope.Request, c Append) (*Changed, error) {
	rule, known := appendRules[c.Event]
	switch {
	case !known:
		return nil, usageRefusal(fmt.Sprintf("plan append takes no event %q", c.Event))
	case !utf8.ValidString(c.Reason):
		return nil, usageRefusal("the reason given with -m is not valid UTF-8 text")
	case !utf8.ValidString(c.Caller.Via):
		return nil, usageRefusal("the name given with --via is not valid UTF-8 text")
	}
	// A blank note says nothing, and a row holds none that is empty.
	if strings.TrimSpace(c.Reason) == "" {
		c.Reason = ""
	}
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	a := &appending{
		engine:  e,
		command: c,
		rule:    rule,
		reading: r,
	}
	if rule.needsReason && c.Reason == "" {
		if a.resolve() == nil && r.view(a.index).run != nil && isRunRestricted(c.Event) {
			return nil, &api.Refusal{Code: api.CodeReasonRequired, Message: "the change needs a reason"}
		}
		return nil, &api.Refusal{
			Code:    api.CodeReasonRequired,
			Message: string(c.Event) + " needs a reason",
			Fix: []string{"ratchet plan append " + string(c.Event) + " " + scope.Quote(c.Target) +
				" -m <reason>" + c.Caller.flags() + r.listing.Flags()},
		}
	}
	if err := a.resolve(); err != nil {
		return nil, err
	}
	return a.run(ctx)
}

// resolve finds the plan of the target, and the step for an event of one.
func (a *appending) resolve() error {
	r, target, event := a.reading, a.command.Target, string(a.command.Event)
	if a.rule.ofStep {
		_, id, qualified := strings.Cut(target, ":")
		if !qualified {
			id = target
		}
		if strings.HasPrefix(id, todoPrefix) {
			qualifier := strings.TrimSuffix(strings.TrimSuffix(target, id), ":")
			return &api.Refusal{
				Code: api.CodeWrongKind,
				Message: fmt.Sprintf(
					"plan append %s takes the ID of a step, which starts with %s, and %s is the ID of a todo, which starts with %s",
					event,
					stepPrefix,
					target,
					todoPrefix,
				),
				Fix: []string{r.listCommand(qualifier, item{id: id, kind: api.ItemKindTodo})},
			}
		}
		found, err := r.lookup("plan append "+event, target, true)
		if err != nil {
			return err
		}
		a.index, a.step = found.plan, found.id
		return nil
	}

	found, err := r.listing.Plan(target)
	if err != nil {
		return err
	}
	a.index = slices.Index(r.listing.Plans, found)
	if a.index < 0 {
		return errors.New("the plan that was found is not in the scope")
	}
	v := r.view(a.index)
	// A ready mark says what is wrong with a plan that can be read under the
	// lock, as the findings that it lists (STA-9).
	if a.command.Event == plan.EventReady {
		if cannotBeRead(v.entry) {
			return a.findings(v)
		}
		return nil
	}
	if refusal := v.unreadable(); refusal != nil {
		return refusal
	}
	return nil
}

// cannotBeRead reports a plan of which not even the findings are complete. A
// bad row is an error too, and is one of the findings that a ready mark lists.
func cannotBeRead(e *status.Entry) bool {
	return slices.ContainsFunc(e.Findings, func(f plan.Finding) bool {
		return f.Code == api.FindingCodeUnreadablePlan
	})
}

func (a *appending) checksRun() bool {
	if a.command.Caller.By == plan.RoleUser && a.command.Caller.Via == "" {
		return false
	}
	return isRunRestricted(a.command.Event)
}

func isRunRestricted(event plan.Event) bool {
	switch event {
	case plan.EventReady, plan.EventUnready, plan.EventPark, plan.EventUnpark, plan.EventReopen, plan.EventAck:
		return true
	}
	return false
}

// run writes the row, or says why not. The rules are applied to the bytes that
// are written over, among the plans that the scope holds then (CON-3).
func (a *appending) run(ctx context.Context) (*Changed, error) {
	r := a.reading
	found := r.listing.Plans[a.index]
	kind := api.ItemKindPlan
	if a.rule.ofStep {
		kind = api.ItemKindStep
	}
	blank := api.Result{ID: a.command.Target, Kind: kind, Plan: r.listing.Name(found)}

	var made appended
	var refused error
	e := a.engine
	if a.checksRun() {
		e = e.withRunGuard(func(run *api.Run) *api.Refusal {
			return &api.Refusal{Code: api.CodeNotAllowed, Message: "a run holds the plan" + holderText(run) +
				", and until it ends only a user can make this change"}
		})
	}
	// Not change, which refuses two files with one ID by what the command found
	// when it looked: decide looks again, and a ready mark says it as one of
	// its findings.
	err := e.write(ctx, r, found.File, false, func(content []byte) ([]byte, error) {
		made = appended{result: blank}
		refused = a.decide(&made, content)
		if refused != nil {
			return nil, refused
		}
		return made.content, nil
	})

	var guard *api.Refusal
	if errors.As(err, &guard) && guard.Code == api.CodeNotAllowed && !errors.Is(err, refused) {
		return nil, err
	}
	changed := &Changed{
		Results:   api.Results{Workspace: r.workspace()},
		Notices:   r.warnings,
		Unchanged: []bool{made.unchanged},
		Appended:  a.command.Event,
	}
	result := made.result
	if result.ID == "" {
		result = blank
	}
	var refusal *api.Refusal
	switch {
	case err == nil:
		result.OK = true
	case !errors.As(err, &refusal):
		return nil, err
	default:
		one := *refusal
		// A refusal of the rules names its target, and one of the write does
		// not.
		if !errors.Is(err, refused) {
			one.Message = a.command.Target + ": " + one.Message
		}
		if one.Path == "" {
			one.Path = result.Plan
		}
		if r.view(a.index).run != nil {
			one.Fix = slices.DeleteFunc(slices.Clone(one.Fix), restrictedFix)
		}
		result.Error, result.After, result.Notes = &one, nil, nil
		changed.Unchanged[0] = false
	}
	changed.Results.Results = []api.Result{result}
	return changed, nil
}

// decide applies the event's rules to one content of the plan, and leaves in
// made what is to be written. It writes nothing.
func (a *appending) decide(made *appended, content []byte) error {
	target := a.command.Target
	v, err := a.reading.current(a.index, content)
	if err != nil {
		var refusal *api.Refusal
		if !errors.As(err, &refusal) {
			refusal = &api.Refusal{Code: api.CodeIO, Message: err.Error()}
		}
		one := *refusal
		one.Message = target + " was not changed: " + one.Message
		return &one
	}
	entry := v.entry
	if a.command.Event == plan.EventReady {
		if refusal := a.findings(v); refusal != nil {
			return refusal
		}
	} else if refusal := v.unreadable(); refusal != nil {
		return refusal
	}

	row := plan.Row{
		At:    a.engine.now(),
		Event: a.command.Event,
		By:    a.command.Caller.By,
		Via:   a.command.Caller.Via,
	}
	step := -1
	if a.rule.ofStep {
		step = slices.IndexFunc(entry.Plan.Steps(), func(s plan.Section) bool { return s.ID == a.step })
		if step < 0 {
			return &api.Refusal{
				Code:    api.CodeIDChanged,
				Message: a.step + " is not in the plan any more; its title may have been edited, which changes its ID",
				Fix:     []string{"ratchet list " + scope.Quote(v.name) + v.listing.Flags()},
			}
		}
		row.Step, row.Title = a.step, entry.Plan.Steps()[step].Title
	}
	made.result.Before = stateOf(entry, step)
	if parked := entry.Parked; parked != nil && a.rule.work {
		return &api.Refusal{
			Code:    api.CodeParked,
			Message: fmt.Sprintf("%s cannot be changed, because the plan is parked: %s", target, parked.Reason),
			Fix:     []string{"ratchet plan append unpark " + scope.Quote(v.name) + v.listing.Flags()},
		}
	}

	switch a.command.Event {
	case plan.EventReady:
		hashes, err := status.Hash(entry.Plan)
		if err != nil {
			return errors.WithMessage(err, "computing the plan's hashes")
		}
		row.Contract, row.Text = hashes.Contract, hashes.Text
		made.result.Notes = closedByDone(entry)
	case plan.EventUnready, plan.EventPark:
		row.Reason = a.command.Reason
	case plan.EventUnpark:
		row.Note = a.command.Reason
		made.unchanged = entry.Parked == nil
	case plan.EventBlock:
		if entry.Report.Steps[step].State == status.StateClosed {
			return a.blockClosed(v, row)
		}
		row.Reason = a.command.Reason
	case plan.EventUnblock:
		row.Note = a.command.Reason
		made.unchanged = entry.Report.Steps[step].Blocked == nil
	case plan.EventReopen:
		if s := entry.Report.Steps[step]; s.State != status.StateClosed && !s.CheckedCounts {
			return &api.Refusal{
				Code: api.CodeNotReopenable,
				Message: fmt.Sprintf("%s cannot be reopened, because the step is %s; only a step that is closed, "+
					"or that was said to be done and waits for acks, is reopened", target, s.State),
				Items: []api.Item{{ID: row.Step, Title: row.Title}},
			}
		}
		row.Reason = a.command.Reason
	default:
	}

	made.content = content
	if !made.unchanged {
		made.content, err = plan.AppendRows(row).Apply(content)
		if err != nil {
			return err
		}
	}
	after := status.Set([]status.File{{Path: v.name, Content: made.content}})
	if len(after) == 1 && after[0].Report != nil {
		made.result.After = stateOf(&after[0], step)
	}
	return nil
}

// stateOf returns the state of the step of the index, or with -1 that of the
// plan, and nil when the plan has no status.
func stateOf(e *status.Entry, step int) *api.ItemState {
	switch {
	case e.Report == nil:
		return nil
	case step < 0:
		return &api.ItemState{Approval: e.Approval.String(), Work: e.Work.String()}
	}
	return &api.ItemState{Status: e.Report.Steps[step].State.String()}
}

// findings refuses a ready mark of a plan that has a finding of STA-9, each of
// which the refusal lists.
func (a *appending) findings(v view) error {
	if cannotBeRead(v.entry) {
		refusal := v.unreadable()
		// Another file with the ID is one more thing wrong, and not why.
		if unreadable := (*status.Unreadable)(nil); errors.As(v.entry.Err, &unreadable) {
			refusal.Code = api.CodeUnreadablePlan
			refusal.Message, refusal.Line = problemsText(unreadable.Problems)
		}
		return refusal
	}
	found := v.entry.ReadyFindings()
	if len(found) == 0 {
		if refusal := v.unreadable(); refusal != nil {
			return refusal
		}
		return nil
	}
	listed := make([]string, len(found))
	for i, f := range found {
		at := ""
		if f.Line > 0 {
			at = fmt.Sprintf("line %d: ", f.Line)
		}
		listed[i] = at + string(f.Code) + ": " + f.Message
	}
	return &api.Refusal{
		Code:    api.CodePlanHasFindings,
		Message: a.command.Target + " cannot be marked ready, because the plan has findings: " + strings.Join(listed, "; "),
		Fix:     v.check(),
		Path:    v.found.Path,
	}
}

// blockClosed refuses a block of a closed step, naming the reopen.
func (a *appending) blockClosed(v view, row plan.Row) error {
	return &api.Refusal{
		Code: api.CodeStepClosed,
		Message: fmt.Sprintf(
			"%s cannot be blocked, because the step %q is closed; it has to be reopened first",
			a.command.Target,
			row.Title,
		),
		Fix:   []string{"ratchet plan append reopen " + a.command.Target + " -m <reason>" + v.listing.Flags()},
		Items: []api.Item{{ID: row.Step, Title: row.Title}},
	}
}

// closedByDone names each step that has no gate command and no ack, which a
// ready mark says, because such a step closes on done alone (STA-9).
func closedByDone(e *status.Entry) []string {
	var notes []string
	for _, step := range e.Report.Steps {
		gate, gateErr := step.Gate()
		acks, ackErr := step.Acks()
		if gateErr == nil && ackErr == nil && len(gate) == 0 && len(acks) == 0 {
			notes = append(notes, fmt.Sprintf(
				"the step %s %q has no gate command and no ack, so it closes on done alone",
				step.ID,
				step.Title,
			))
		}
	}
	return notes
}

func restrictedFix(fix string) bool {
	words, ok := strings.CutPrefix(fix, "ratchet plan append ")
	event, _, _ := strings.Cut(words, " ")
	return ok && isRunRestricted(plan.Event(event))
}
