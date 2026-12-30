package engine

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// Verb is what a command does to the todos it is given. Its values are the
// command names.
type Verb string

const (
	// VerbStart marks a todo as in progress.
	VerbStart Verb = "start"
	// VerbDone marks a todo as complete.
	VerbDone Verb = "done"
	// VerbSkip skips a todo and records the reason.
	VerbSkip Verb = "skip"
	// VerbReset resets a todo to open.
	VerbReset Verb = "reset"
)

// Caller is who ran a command (STA-3).
type Caller struct {
	// By is the role that ran the command.
	By plan.Role
	// Via is the name of the tool that ran the command, when supplied.
	Via string
	// ByGiven is set when the caller said By, which a command printed for it to
	// run has to say again (STA-3).
	ByGiven bool
}

// TodoChange is a command that changes todos.
type TodoChange struct {
	// Verb is the change to make to each todo.
	Verb Verb
	// IDs are the todo IDs as written by the caller.
	IDs []string
	// Caller identifies who requested the change.
	Caller Caller
	// Reason is why the todos are skipped.
	Reason string
	// OutOfOrder starts a todo that the order of the steps or a dependency
	// would refuse, and records it (ORD-4). No output of Ratchet says how it is
	// asked for.
	OutOfOrder bool
}

// fingerprintWait is how long a start waits for the fingerprint of a
// repository that sets no timeout. The default of a gate, 20 minutes, is too
// long to hold up the start of a todo.
const fingerprintWait = 2 * time.Minute

// fingerprintRounds is how often a start takes the fingerprints of the
// repositories that the plan's "repos" has gained since the last time.
const fingerprintRounds = 3

// todoRule is one command's change of a todo's mark (FMT-8).
type todoRule struct {
	to plan.State
	// from are the states that are changed. A todo in the state to, and not
	// among them, is left as it is.
	from []plan.State
}

var todoRules = map[Verb]todoRule{
	VerbStart: {to: plan.StateInProgress, from: []plan.State{plan.StateOpen}},
	VerbDone:  {to: plan.StateDone, from: []plan.State{plan.StateInProgress}},
	// A skip of a skipped todo records another reason, which is the one repeat
	// that writes (FMT-7).
	VerbSkip:  {to: plan.StateSkipped, from: []plan.State{plan.StateOpen, plan.StateInProgress, plan.StateSkipped}},
	VerbReset: {to: plan.StateOpen, from: []plan.State{plan.StateInProgress, plan.StateDone, plan.StateSkipped}},
}

// ChangeTodos changes the todos named, plan by plan, each plan in one write
// (AGC-2, CON-4). Every ID is found before the first write, and what stops the
// whole command is returned as an error. What one ID is refused for is the
// error of its result.
func (e Engine) ChangeTodos(ctx context.Context, q scope.Request, c TodoChange) (*Changed, error) {
	ids := SplitIDs(c.IDs)
	if len(ids) == 0 {
		return nil, usageRefusal(string(c.Verb) + " needs an ID")
	}
	if c.Verb == VerbDone && len(ids) > 1 && slices.ContainsFunc(ids, IsStepID) {
		return nil, e.stepAlone(q, ids, c.Caller)
	}
	switch {
	case c.Verb == VerbSkip && !utf8.ValidString(c.Reason):
		return nil, usageRefusal("the reason given with -m is not valid UTF-8 text")
	case !utf8.ValidString(c.Caller.Via):
		return nil, usageRefusal("the name given with --via is not valid UTF-8 text")
	}
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	if c.Verb == VerbSkip && strings.TrimSpace(c.Reason) == "" {
		return nil, &api.Refusal{
			Code:    api.CodeReasonRequired,
			Message: "skip needs the reason that the todo is not done",
			Fix:     []string{"ratchet skip " + quoteAll(ids) + " -m <reason>" + c.Caller.flags() + r.listing.Flags()},
		}
	}
	items, err := r.resolve(string(c.Verb), ids, c.Verb == VerbStart)
	if err != nil {
		return nil, err
	}

	changed := &Changed{
		Results:   api.Results{Results: make([]api.Result, len(items)), Workspace: r.workspace()},
		Unchanged: make([]bool, len(items)),
	}
	var plans []int
	for _, i := range items {
		if !slices.Contains(plans, i.plan) {
			plans = append(plans, i.plan)
		}
	}
	for _, index := range plans {
		var of []item
		var at []int
		for n, i := range items {
			if i.plan == index {
				of, at = append(of, i), append(at, n)
			}
		}
		results, changes := e.changePlan(ctx, r, index, of, c)
		for n, result := range results {
			changed.Results.Results[at[n]], changed.Unchanged[at[n]] = result, !changes[n]
		}
	}
	changed.Notices = r.warnings
	return changed, nil
}

func quoteAll(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = scope.Quote(a)
	}
	return strings.Join(quoted, " ")
}

// decision is what the rules say of the items of one plan, for one content of
// its file.
type decision struct {
	results []api.Result
	// changes marks each result whose item the write is to change.
	changes []bool
	edits   []plan.Edit
	// repos are the plan's, whose fingerprints a start row needs, and unmarked
	// is set when those were not given.
	repos    []string
	unmarked bool
}

// trees are the fingerprints of repositories, nil for one that could not be
// taken, and why it could not.
type trees struct {
	of  map[string]*string
	why map[string]string
}

// lacks returns those of the repositories that no fingerprint was tried for.
func (t *trees) lacks(repos []string) []string {
	return slices.DeleteFunc(slices.Clone(repos), func(repo string) bool {
		if t == nil {
			return false
		}
		_, tried := t.of[repo]
		return tried
	})
}

// row returns what a start row holds for the repositories, and a note for each
// that has no fingerprint.
func (t *trees) row(repos []string) (of map[string]*string, notes []string) {
	of = map[string]*string{}
	for _, repo := range repos {
		of[repo] = t.of[repo]
		if of[repo] != nil {
			continue
		}
		why, tried := t.why[repo]
		if !tried {
			why = "the plan's repos changed each time that they were taken"
		}
		notes = append(notes, "no fingerprint of "+repo+" was recorded, so the files before this step are not known: "+why)
	}
	return of, notes
}

// changePlan writes the changes to one plan, and returns a result for each of
// its items, and whether the item was to be changed. The rules are applied to
// the bytes that are written over, so that what another process did since the
// plan was read is seen (CON-3).
func (e Engine) changePlan(
	ctx context.Context, r *reading, index int, items []item, c TodoChange,
) ([]api.Result, []bool) {
	found := r.listing.Plans[index]
	name := r.listing.Name(found)
	var taken *trees
	var made decision
	var err error
	// git runs with no lock held, so a plan that needs fingerprints is decided
	// on once without them, and written when they were taken (GATE-8). Its
	// repositories can change meanwhile, and the row is written once.
	if c.OutOfOrder {
		e = e.withRunGuard(func(run *api.Run) *api.Refusal {
			return &api.Refusal{Code: api.CodeHeldByRun, Message: "a run holds the plan" + holderText(run)}
		})
	}
	for round := 0; ; round++ {
		made = decision{}
		err = e.change(ctx, r, found.File, false, func(content []byte) ([]byte, error) {
			made = e.decide(r, index, items, c, content, taken, round == fingerprintRounds)
			if made.unmarked || len(made.edits) == 0 {
				return content, nil
			}
			return plan.Compose(made.edits...).Apply(content)
		})
		if !made.unmarked || err != nil {
			break
		}
		taken = e.fingerprints(ctx, r, found.File, made.repos, taken)
		// A fingerprint that an interrupt cut off is no reason to go on.
		if ctx.Err() != nil {
			err = &api.Refusal{Code: api.CodeIO, Message: "the command was interrupted, so nothing was written: " + ctx.Err().Error()}
			break
		}
	}

	results := made.results
	if results == nil {
		results = make([]api.Result, len(items))
		for n, i := range items {
			results[n] = api.Result{ID: i.given, Kind: i.kind, Plan: name}
		}
	}
	changes := made.changes
	if changes == nil {
		changes = make([]bool, len(items))
	}
	if err == nil {
		return results, changes
	}
	var refusal *api.Refusal
	if !errors.As(err, &refusal) {
		refusal = &api.Refusal{Code: api.CodeIO, Message: err.Error()}
	}
	for n := range results {
		// What was refused keeps its refusal, and what needed no write
		// succeeded.
		if made.results != nil && !made.changes[n] {
			continue
		}
		// The failure is of the plan's one write, so each result says which
		// item it was to change.
		one := *refusal
		one.Message = items[n].given + ": " + one.Message
		if one.Path == "" {
			one.Path = name
		}
		results[n].OK, results[n].Error, results[n].After, results[n].Notes = false, &one, nil, nil
	}
	return results, changes
}

// current is the status of a plan's content among the plans that the scope
// holds now. The scope is listed again, since a copy or a rename of a plan since
// the command looked changes what its status is (ID-2, ORD-9). The cost is
// measured in docs/concurrency.md (CON-3).
func (r *reading) current(index int, content []byte) (view, error) {
	found := r.listing.Plans[index]
	if !plan.Parse(content).IsPlan {
		return view{}, &api.Refusal{Code: api.CodeNotAPlan, Message: "the file is not a plan any more"}
	}
	listing, err := scope.Open(r.request)
	if err != nil {
		return view{}, errors.WithMessage(err, "listing the plans again")
	}
	file, err := os.Stat(found.File)
	if err != nil {
		return view{}, errors.Wrap(err, "reading the plan")
	}
	at := slices.IndexFunc(listing.Plans, func(f *scope.Found) bool {
		other, err := os.Stat(f.File)
		return err == nil && os.SameFile(file, other)
	})
	if at < 0 {
		return view{}, &api.Refusal{Code: api.CodeIDChanged, Message: "the plan is not in the scope any more"}
	}
	entries := listing.StatusWith(listing.Plans[at], content)
	return view{listing: listing, found: listing.Plans[at], entry: &entries[at], name: r.listing.Name(found)}, nil
}

// decide applies the rules of each command to each item, for one content of the
// plan. It writes nothing.
func (e Engine) decide(
	r *reading, index int, items []item, c TodoChange, content []byte, taken *trees, last bool,
) decision {
	found := r.listing.Plans[index]
	name := r.listing.Name(found)
	made := decision{results: make([]api.Result, len(items)), changes: make([]bool, len(items))}
	for n, i := range items {
		made.results[n] = api.Result{ID: i.given, Kind: i.kind, Plan: name}
	}
	refuseAll := func(refusal *api.Refusal) decision {
		for n, i := range items {
			one := *refusal
			one.Message = i.given + " was not changed: " + one.Message
			made.results[n].Error = &one
		}
		return made
	}

	v, err := r.current(index, content)
	if err != nil {
		var refusal *api.Refusal
		if !errors.As(err, &refusal) {
			refusal = &api.Refusal{Code: api.CodeIO, Message: err.Error()}
		}
		refused := *refusal
		refused.Path = name
		return refuseAll(&refused)
	}
	entry := v.entry
	if entry.Err != nil {
		return refuseAll(v.unreadable())
	}

	w := writing{
		engine: e, listing: v.listing, file: found.File, entry: entry, command: c, name: name, at: e.now(),
		steps: entry.Plan.Steps(), edited: map[string]struct{}{},
	}
	for n, i := range items {
		result := &made.results[n]
		changes, refusal := w.item(i, result)
		if refusal != nil {
			refusal.Path = name
			result.Error = refusal
			continue
		}
		result.OK, made.changes[n] = true, changes
	}
	made.edits = w.edits

	if len(w.starting) > 0 {
		var rows []plan.Row
		for _, step := range w.starting {
			if slices.ContainsFunc(entry.Plan.Rows, func(row plan.Row) bool {
				return row.Event == plan.EventStart && row.Step == step.ID
			}) {
				continue
			}
			if missing := taken.lacks(entry.Plan.Repos); !last && (taken == nil || len(missing) > 0) {
				made.repos, made.unmarked = missing, true
				w.after(&made, content, items)
				return made
			}
			rows = append(rows, plan.Row{
				At: w.at, Event: plan.EventStart, By: plan.RoleRatchet, Step: step.ID, Title: step.Title,
			})
		}
		if len(rows) > 0 {
			of, notes := taken.row(entry.Plan.Repos)
			for i := range rows {
				rows[i].Trees = of
			}
			w.note(&made, notes...)
		}
		rows = append(rows, w.overrides...)
		if len(rows) > 0 {
			made.edits = append(made.edits, plan.AppendRows(rows...))
		}
		if entry.Work == status.WorkNotStarted && !approved(entry.Approval) {
			w.note(&made, "starting this plan says that it was approved, and it is "+entry.Approval.String()+
				"; if it was not approved, stop and ask the user")
		}
	}
	w.after(&made, content, items)
	return made
}

// approved reports an approval that counts (STA-6).
func approved(a status.Approval) bool {
	return a == status.ApprovalReady || a == status.ApprovalEditedSinceReady
}

func (e Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// writing is what one command changes in one plan.
type writing struct {
	engine Engine
	// listing is the scope as it is under the lock, and file the plan's.
	listing *scope.Listing
	file    string
	entry   *status.Entry
	command TodoChange
	name    string
	at      time.Time
	steps   []plan.Section

	edits []plan.Edit
	// qualifier is the plan ID and colon that the item in hand was given with,
	// or "". A printed command keeps it, since the bare ID can be in two plans.
	qualifier string
	// edited are the todos that an edit changes, by ID.
	edited map[string]struct{}
	// starting are the steps in which a todo is started, and overrides the rows
	// of those started out of order.
	starting  []plan.Section
	overrides []plan.Row
}

// note adds to the first result of an item that is changed.
func (w *writing) note(made *decision, notes ...string) {
	for n := range made.results {
		if made.changes[n] {
			made.results[n].Notes = append(made.results[n].Notes, notes...)
			return
		}
	}
}

// item applies the rules to one item, and reports whether it is to be changed.
func (w *writing) item(i item, result *api.Result) (changes bool, refusal *api.Refusal) {
	at, todo, ok := w.locate(i)
	if !ok {
		return false, &api.Refusal{
			Code: api.CodeIDChanged,
			Message: i.id + " is not in the plan any more; its text may have been edited, which changes its ID, " +
				"so list the IDs again",
			Fix: []string{w.list()},
		}
	}
	step, report := w.steps[at], w.entry.Report.Steps[at]
	w.qualifier = strings.TrimSuffix(i.given, i.id)
	if i.kind == api.ItemKindStep {
		result.Before = &api.ItemState{Status: report.State.String()}
	} else {
		result.Before = &api.ItemState{State: todoStates[todo.State]}
	}
	// A park refuses what would change nothing too (STA-7, FMT-8).
	if parked := w.entry.Parked; parked != nil {
		refusal := &api.Refusal{
			Code:    api.CodeParked,
			Message: fmt.Sprintf("%s cannot be changed, because the plan is parked: %s", i.id, parked.Reason),
			Fix:     []string{"ratchet plan append unpark " + scope.Quote(w.name) + w.listing.Flags()},
		}
		if w.held() {
			refusal.Fix = nil
		}
		return false, refusal
	}
	closed := report.State == status.StateClosed
	if i.kind == api.ItemKindStep {
		return w.startStep(at, closed)
	}

	rule := todoRules[w.command.Verb]
	applies := slices.Contains(rule.from, todo.State)
	again := w.command.Verb == VerbSkip && todo.State == plan.StateSkipped
	switch {
	case !applies && todo.State == rule.to:
		return false, nil
	// A closed step takes the row that a mark is missing, and no other one.
	case closed && again:
		if w.hasSkipRow(step, todo) {
			return false, nil
		}
	case closed:
		return false, w.stepClosed(i.id, step)
	case !applies:
		return false, w.wrongState(todo)
	}
	if w.command.Verb == VerbStart {
		if refusal := w.order(at, i.id); refusal != nil {
			return false, refusal
		}
		w.start(at, todo)
		return true, nil
	}
	w.edited[todo.ID] = struct{}{}
	switch w.command.Verb {
	case VerbDone:
		w.edits = append(w.edits, plan.FinishTodo(todo.ID))
	case VerbSkip:
		w.edits = append(w.edits, plan.SkipTodo(todo.ID, w.command.Reason, w.at, w.command.Caller.By, w.command.Caller.Via))
	case VerbReset:
		w.edits = append(w.edits, plan.ResetTodo(todo.ID))
	case VerbStart:
	}
	return true, nil
}

// locate finds the item in the content that is written over: the index of its
// step, and for a todo the todo.
func (w *writing) locate(i item) (step int, todo plan.Todo, ok bool) {
	for n, s := range w.steps {
		if i.kind == api.ItemKindStep && s.ID == i.id {
			return n, todo, true
		}
		for _, t := range s.Todos {
			if i.kind == api.ItemKindTodo && t.ID == i.id {
				return n, t, true
			}
		}
	}
	return 0, todo, false
}

// startStep starts every open todo of a step. The refusals of a start apply to
// a step with none too (FMT-8).
func (w *writing) startStep(at int, closed bool) (bool, *api.Refusal) {
	step := w.steps[at]
	if closed {
		return false, w.stepClosed(step.ID, step)
	}
	if refusal := w.order(at, step.ID); refusal != nil {
		return false, refusal
	}
	changes := false
	for _, todo := range step.Todos {
		if todo.State == plan.StateOpen {
			w.start(at, todo)
			changes = true
		}
	}
	return changes, nil
}

// start adds the start of a todo, with the row of an override where the order
// would have refused it.
func (w *writing) start(at int, todo plan.Todo) {
	// A step and one of its todos can both be given.
	if _, edited := w.edited[todo.ID]; edited {
		return
	}
	step := w.steps[at]
	w.edited[todo.ID] = struct{}{}
	w.edits = append(w.edits, plan.StartTodo(todo.ID))
	if !slices.ContainsFunc(w.starting, func(s plan.Section) bool { return s.ID == step.ID }) {
		w.starting = append(w.starting, step)
	}
	unclosed, waiting := w.ahead(at)
	if len(unclosed) == 0 && len(waiting) == 0 {
		return
	}
	row := plan.Row{
		At: w.at, Event: plan.EventOutOfOrder, By: w.command.Caller.By, Via: w.command.Caller.Via,
		Step: step.ID, Title: step.Title, Todo: todo.ID, Steps: []string{}, Plans: []string{},
	}
	for _, n := range unclosed {
		row.Steps = append(row.Steps, w.steps[n].ID)
	}
	for _, d := range waiting {
		row.Plans = append(row.Plans, d.ID)
	}
	w.overrides = append(w.overrides, row)
}

// ahead returns what a start in the step would be ahead of: the steps above it
// that are not closed, and the dependencies not met.
func (w *writing) ahead(at int) (unclosed []int, waiting []status.Dependency) {
	for n := range at {
		if w.entry.Report.Steps[n].State != status.StateClosed {
			unclosed = append(unclosed, n)
		}
	}
	return unclosed, w.entry.Waiting()
}

// order refuses a start that a dependency or an earlier step holds (ORD-1,
// ORD-9). The refusal says what would end the hold, and nothing else.
func (w *writing) order(at int, id string) *api.Refusal {
	return w.orderFor(at, id, false)
}

// orderFor refuses a start that a dependency or an earlier step holds
// (ORD-1, ORD-9). When closing, the fix names the close only when the
// step being closed has no open todos of its own.
func (w *writing) orderFor(at int, id string, closing bool) *api.Refusal {
	if w.command.OutOfOrder {
		return nil
	}
	unclosed, waiting := w.ahead(at)
	switch {
	case len(waiting) > 0:
		return w.waiting(id, waiting)
	case len(unclosed) == 0:
		return nil
	}
	first := w.steps[unclosed[0]]
	fix := w.list()
	// With every todo done, the close is what the step waits for (ORD-1).
	open := 0
	for _, todo := range first.Todos {
		if todo.State == plan.StateOpen || todo.State == plan.StateInProgress {
			open++
		}
	}
	if closing {
		for _, todo := range w.steps[at].Todos {
			if todo.State == plan.StateOpen || todo.State == plan.StateInProgress {
				open++
			}
		}
	}
	if open == 0 {
		fix = "ratchet done " + scope.Quote(first.ID) + w.listing.Flags()
	}
	return &api.Refusal{
		Code: api.CodeOutOfOrder,
		Message: fmt.Sprintf(
			"%s cannot be started, because the step %s %q above it is not closed: %s",
			id,
			first.ID,
			first.Title,
			w.needs(unclosed[0]),
		),
		Fix:   []string{fix},
		Items: []api.Item{{ID: first.ID, Title: first.Title}},
	}
}

// needs says what a step still needs to close.
func (w *writing) needs(at int) string {
	step := w.entry.Report.Steps[at]
	open := 0
	for _, todo := range w.steps[at].Todos {
		if todo.State == plan.StateOpen || todo.State == plan.StateInProgress {
			open++
		}
	}
	switch {
	case open == 1:
		return "it has 1 todo to finish"
	case open > 1:
		return fmt.Sprintf("it has %d todos to finish", open)
	}
	if step.State == status.StateWaitingForAcks {
		var missing []string
		acks, err := step.Acks()
		for _, ack := range acks {
			if ack.Given == nil {
				missing = append(missing, ack.Name)
			}
		}
		// While a run holds the plan, nothing names an ack (RUN-2).
		if err == nil && !w.held() {
			return "it is waiting for these acks from a user: " + strings.Join(missing, ", ")
		}
		return "it is waiting for an ack from a user"
	}
	commands, err := step.Gate()
	switch {
	case err != nil:
		return "its gate cannot be read"
	case len(commands) > 0:
		return "its todos are finished, and it is waiting for a gate pass to close it"
	}
	return "its todos are finished, and it has not been closed"
}

func (w *writing) held() bool {
	run, err := w.engine.activeRun(w.file)
	return err != nil || run != nil
}

// waiting refuses a start in a plan with a dependency that is not met, naming
// each by title, ID and count (ORD-9).
func (w *writing) waiting(id string, waiting []status.Dependency) *api.Refusal {
	var named []string
	var items []api.Item
	for _, d := range waiting {
		var text string
		switch {
		case d.State == status.DependencyStateUnresolved:
			text = d.ID + " (" + unresolved(d, w.listing) + ")"
		case d.State == status.DependencyStateParked:
			text = fmt.Sprintf("%q %s (parked: %s)", d.Title, d.ID, d.Reason)
		case d.Reason != "":
			text = fmt.Sprintf("%q %s (%s)", d.Title, d.ID, d.Reason)
		default:
			text = fmt.Sprintf("%q %s (%d of %d steps before landing closed)", d.Title, d.ID, d.Closed, d.BeforeLanding)
		}
		named = append(named, text)
		items = append(items, api.Item{ID: d.ID, Title: d.Title, Path: d.Path})
	}
	return &api.Refusal{
		Code:    api.CodeWaiting,
		Message: id + " cannot be started, because the plan is waiting on " + strings.Join(named, ", "),
		Fix:     []string{w.list()},
		Items:   items,
	}
}

func unresolved(d status.Dependency, l *scope.Listing) string {
	// An entry with a reason was found, in more than one file.
	if d.Reason != "" {
		return d.Reason + ": " + strings.Join(l.WithID(d.ID), ", ")
	}
	return "no plan has this ID in " + l.Searched() + ", and a wider scope may find it"
}

// list is the command that shows the plan.
func (w *writing) list() string {
	return "ratchet list " + scope.Quote(w.name) + w.listing.Flags()
}

func (w *writing) stepClosed(id string, step plan.Section) *api.Refusal {
	refusal := &api.Refusal{
		Code: api.CodeStepClosed,
		Message: fmt.Sprintf(
			"%s cannot be changed, because the step %s %q is closed; it has to be reopened first",
			id,
			step.ID,
			step.Title,
		),
		Fix:   []string{"ratchet plan append reopen " + w.qualifier + step.ID + " -m <reason>" + w.listing.Flags()},
		Items: []api.Item{{ID: step.ID, Title: step.Title}},
	}
	if w.held() {
		refusal.Fix = nil
	}
	return refusal
}

// wrongState refuses a command that does not apply to the todo's mark (FMT-8).
func (w *writing) wrongState(todo plan.Todo) *api.Refusal {
	flags := w.listing.Flags()
	ref := w.qualifier + todo.ID
	refusal := &api.Refusal{Items: []api.Item{{ID: todo.ID, Title: todo.Text}}}
	switch {
	case w.command.Verb == VerbDone && todo.State == plan.StateOpen:
		refusal.Code = api.CodeTodoNotStarted
		refusal.Message = todo.ID + " is open, so it cannot be finished before it is started"
		refusal.Fix = []string{"ratchet start " + ref + flags}
	case w.command.Verb == VerbSkip:
		refusal.Code = api.CodeSkipDone
		refusal.Message = todo.ID + " is done, so it cannot be skipped before it is reset"
		refusal.Fix = []string{
			"ratchet reset " + ref + flags,
			"ratchet skip " + ref + " -m <reason>" + flags,
		}
	default:
		verbed := map[Verb]string{VerbStart: "started", VerbDone: "finished"}
		refusal.Code = api.CodeTodoFinished
		refusal.Message = fmt.Sprintf(
			"%s is %s, so it cannot be %s",
			todo.ID,
			todoStates[todo.State],
			verbed[w.command.Verb],
		)
		refusal.Fix = []string{"ratchet reset " + ref + flags}
	}
	return refusal
}

func (w *writing) hasSkipRow(step plan.Section, todo plan.Todo) bool {
	return slices.ContainsFunc(w.entry.Plan.Rows, func(row plan.Row) bool {
		return row.Event == plan.EventSkip && row.Step == step.ID && row.Todo == todo.ID
	})
}

// after gives each result that succeeded the state its item will be in.
func (w *writing) after(made *decision, content []byte, items []item) {
	next := content
	if len(made.edits) > 0 {
		edited, err := plan.Compose(made.edits...).Apply(content)
		if err != nil {
			// The write fails the same way, and says why.
			return
		}
		next = edited
	}
	written := plan.Parse(next)
	after := status.Set([]status.File{{Path: w.name, Content: next}})[0]
	for n, i := range items {
		result := &made.results[n]
		if !result.OK {
			continue
		}
		for s, step := range written.Steps() {
			if i.kind == api.ItemKindStep && step.ID == i.id && after.Report != nil {
				result.After = &api.ItemState{Status: after.Report.Steps[s].State.String()}
				result.Notes = append(result.Notes, w.startedIn(step, made.changes[n]))
			}
			for _, todo := range step.Todos {
				if i.kind == api.ItemKindTodo && todo.ID == i.id {
					result.After = &api.ItemState{State: todoStates[todo.State]}
				}
			}
		}
	}
}

// startedIn says which todos a start of a step began, or that it had none to
// begin.
func (w *writing) startedIn(step plan.Section, changes bool) string {
	if !changes {
		return "no todo in the step is open"
	}
	var started []string
	for _, todo := range step.Todos {
		if _, edited := w.edited[todo.ID]; edited {
			started = append(started, todo.ID+" ("+todo.Text+")")
		}
	}
	return "started " + strings.Join(started, ", ")
}

// fingerprints takes the fingerprint of each repository, with no lock held,
// and adds it to those taken before. One that cannot be taken is nil, and the
// start goes on (STA-2).
func (e Engine) fingerprints(ctx context.Context, r *reading, file string, repos []string, before *trees) *trees {
	taken := before
	if taken == nil {
		taken = &trees{of: map[string]*string{}, why: map[string]string{}}
	}
	for _, repo := range repos {
		tree, err := e.fingerprint(ctx, r, file, repo)
		if err != nil {
			taken.of[repo], taken.why[repo] = nil, err.Error()
			continue
		}
		taken.of[repo] = &tree
	}
	return taken
}

func (e Engine) fingerprint(ctx context.Context, r *reading, file, repo string) (string, error) {
	workspace := r.listing.Workspace
	dir, err := workspace.GateDir(repo, ".")
	if err != nil {
		return "", err
	}
	settings, err := workspace.Repository(repo)
	if err != nil {
		return "", err
	}
	if e.Git == nil {
		return "", errors.New("there is no git")
	}
	g, err := e.Git()
	if err != nil {
		return "", err
	}
	timeout := settings.Timeout
	if timeout == 0 {
		timeout = fingerprintWait
	}
	tree, err := g.Fingerprint(ctx, dir, git.FingerprintOptions{Plan: file, Timeout: timeout})
	if err != nil {
		return "", errors.WithMessage(err, "taking the fingerprint of "+dir)
	}
	return tree, nil
}
