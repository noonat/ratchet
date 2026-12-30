package engine

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

const (
	commandDonePrefix  = "ratchet done "
	commandStartPrefix = "ratchet start "
	planChanged        = "the plan changed while the gate ran; run the close again"
)

// StepClose is one ratchet done on a step (AGC-3), or with Acks one ratchet
// plan append ack, whose last ack closes the step (GATE-5).
type StepClose struct {
	// Step is the ID of the step, which can be given with its plan's ID.
	Step string
	// Acks are the names of the acks given.
	Acks   []string
	Caller Caller
	// Env is the environment that the commands of the gate inherit (ENG-2).
	Env []string
	// Output, when set, gets each line of the gate's output as it arrives.
	Output func(GateLine)
	// BeforeClose, when set, is called between a gate that passed and the write
	// that closes the step, with no lock held. An error from it refuses the
	// close, and the gate's rows are written all the same.
	BeforeClose func(context.Context, *GateCheck) error
}

// CloseReport is what CloseStep did.
type CloseReport struct {
	// Document holds the one result of the step.
	Document api.Results
	// Unchanged is set for a step that was closed already, and for acks that
	// were all given already.
	Unchanged bool
	// Notices say what did not stop the close.
	Notices []string
	// Failures are why the step did not close, to be said after the document.
	Failures []error
}

// closer is one CloseStep and the step that it is for.
type closer struct {
	engine  Engine
	command StepClose
	reading *reading
	// index is the plan's in the reading.
	index int
	// file is the plan's, and name what output calls it.
	file string
	name string
	step plan.Section
	// plan is the parse that the gate is run for, and acks those of the step in
	// it.
	plan *plan.Plan
	acks []plan.Ack
	// gate are the commands that the step had then.
	gate []status.Command
	// names are the acks given, each once, and channel how they were.
	names   []string
	channel plan.Channel
}

// written is what one write of a close found and did. A change can be called
// more than once, and only the last call's is kept.
type written struct {
	refusal  *api.Refusal
	canceled bool
	// finished are the todos that the write marks done.
	finished []plan.Todo
	status   status.State
	acks     api.CloseAcks
	// missing are the acks that the step waits for.
	missing []string
	// elsewhere is set when another command closed the step while the gate ran.
	elsewhere bool
	// recorded is set when acks that were not the last were written.
	recorded bool
}

// CloseStep closes a step: it finishes the todos in progress, runs the gate,
// reusing the passes that still hold, and writes the marks, the gate's rows and
// the close or checked row in one write (AGC-3, CON-4). A step with an open
// todo is refused before anything runs. What the step is refused for is the
// error of its result, and an error is what stopped the command before the step
// was known, or before a command of the gate ran.
//
// With Acks it records them, as GATE-5 says, and finishes no todo. Only the last
// of the step's acks asks for the close.
func (e Engine) CloseStep(ctx context.Context, q scope.Request, c StepClose) (*CloseReport, error) {
	if !utf8.ValidString(c.Caller.Via) {
		return nil, usageRefusal("the name given with --via is not valid UTF-8 text")
	}
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	verb := "done"
	if len(c.Acks) > 0 {
		verb = "plan append ack"
	}
	found, err := r.lookup(verb, c.Step, true)
	if err != nil {
		return nil, err
	}
	if found.kind != api.ItemKindStep {
		return nil, &api.Refusal{
			Code: api.CodeWrongKind,
			Message: fmt.Sprintf("%s takes the ID of a step, which starts with %s, and %s is the ID of a todo",
				verb, stepPrefix, c.Step),
			Fix: []string{r.listCommand("", found)},
		}
	}
	v := r.view(found.plan)
	steps := v.entry.Plan.Steps()
	i := slices.IndexFunc(steps, func(s plan.Section) bool { return s.ID == found.id })
	if i < 0 {
		return nil, errors.New("the step that was found is not in its plan")
	}
	s := &closer{
		engine: e, command: c, reading: r, index: found.plan, file: v.found.File, name: v.name,
		step: steps[i], plan: v.entry.Plan,
	}
	for _, name := range c.Acks {
		if !slices.Contains(s.names, name) {
			s.names = append(s.names, name)
		}
	}
	if s.acking() {
		s.channel = ackChannel(c.Caller, c.Env, q.Dir)
	}
	state := v.entry.Report.Steps[i]
	result := api.Result{
		ID: c.Step, Kind: api.ItemKindStep, Plan: v.name,
		Before: &api.ItemState{Status: state.State.String()},
	}
	report := &CloseReport{
		Document: api.Results{Results: []api.Result{result}, Workspace: r.workspace()},
		Notices:  r.warnings,
	}
	refused := func(refusal *api.Refusal) (*CloseReport, error) {
		s.holdBack(refusal)
		if refusal.Path == "" {
			refusal.Path = s.name
		}
		report.Document.Results[0].Error = refusal
		report.Failures = append(report.Failures, refusal)
		return report, nil
	}

	// Acks and Gate say why they are unknown in the same words, which CheckGate
	// refuses with.
	acks, _ := state.Acks()
	for _, a := range acks {
		s.acks = append(s.acks, a.Ack)
	}
	s.gate, _ = state.Gate()

	unchanged := func() (*CloseReport, error) {
		report.Document.Results[0].OK, report.Unchanged = true, true
		report.Document.Results[0].After = &api.ItemState{Status: state.State.String()}
		return report, nil
	}
	if s.acking() {
		if refusal := cmp.Or(s.parked(v), s.held(api.CodeNotAllowed)); refusal != nil {
			return refused(refusal)
		}
		add, missing, refusal := s.admit(v, i)
		switch {
		case refusal != nil:
			return refused(refusal)
		case len(add) == 0:
			noteMissing(&report.Document.Results[0], missing)
			return unchanged()
		case len(missing) > 0:
			last, err := s.give(ctx, report, refused)
			if !last {
				return report, err
			}
		}
		if refusal := s.mistyped(s.plan, s.step); refusal != nil {
			return refused(refusal)
		}
	} else {
		if refusal := cmp.Or(s.parked(v), s.held(api.CodeHeldByRun)); refusal != nil {
			return refused(refusal)
		}
		if state.State == status.StateClosed {
			return unchanged()
		}
		if refusal := cmp.Or(s.open(v, i), s.mistyped(s.plan, s.step)); refusal != nil {
			return refused(refusal)
		}
	}

	check, err := s.check(ctx)
	if err != nil {
		var refusal *api.Refusal
		if errors.As(gateRefusal(v, err), &refusal) {
			return refused(refusal)
		}
		return nil, err
	}
	report.Notices = slices.Concat(report.Notices, gateNotices(check))

	// The hook is outside the lock, since what it runs can take long.
	var hook error
	if check.Passed && c.BeforeClose != nil {
		hook = c.BeforeClose(ctx, check)
	}

	// A cancel does not stop the write at once: the todos are to be marked, and
	// the commands that ended before it have rows (STA-2).
	limited, stop := withGrace(ctx, cmp.Or(e.CancelLimit, defaultCancelLimit))
	defer stop()
	// The lists are of JSON, so they are empty and not null when nothing was
	// read.
	none := api.CloseAcks{Declared: []string{}, Given: []string{}}
	w := written{acks: none}
	var runRefusal *api.Refusal
	// A close can still record the gate and todo results when a run holds the
	// plan. Pass the refusal to the edit so it leaves out the close itself.
	e = s.withCloseGuard(api.CodeHeldByRun, &runRefusal)
	err = e.change(limited, r, s.file, false, func(content []byte) ([]byte, error) {
		w = written{canceled: check.Canceled || ctx.Err() != nil, acks: none}
		return s.write(content, check, hook, runRefusal, &w)
	})

	res := &report.Document.Results[0]
	res.Close = &api.Close{Gates: check.Runs, Acks: w.acks, Status: w.status.String()}
	if err != nil {
		// Nothing was written, unless only the folder could not be flushed.
		if unflushed := (*UnflushedError)(nil); !errors.As(err, &unflushed) {
			res.Close.Status = state.State.String()
		}
		if len(check.Rows) > 0 {
			err = unrecorded(s.name, err)
		}
		var refusal *api.Refusal
		if !errors.As(err, &refusal) {
			return nil, err
		}
		res.Error = refusal
		report.Failures = append(report.Failures, err)
		return report, nil
	}
	s.describe(res, &w)
	switch {
	case w.canceled:
		left := "the close was canceled, so the step was not closed, "
		if s.acking() {
			left = "the ack was canceled, so no ack is recorded and the step was not closed, "
		}
		report.Failures = append(report.Failures, errors.New(left+"and a command that was canceled is not recorded"))
	case w.refusal != nil:
		return refused(w.refusal)
	default:
		res.OK = true
		res.After = &api.ItemState{Status: w.status.String()}
	}
	return report, nil
}

// describe adds what the write did to the result.
func (s *closer) describe(res *api.Result, w *written) {
	if len(w.finished) > 0 {
		var finished []string
		for _, todo := range w.finished {
			finished = append(finished, todo.ID+" ("+todo.Text+")")
		}
		res.Notes = append(res.Notes, "finished "+strings.Join(finished, ", "))
	}
	if w.refusal != nil || w.canceled {
		return
	}
	if w.elsewhere {
		res.Notes = append(res.Notes, "another command closed the step while the gate ran")
	}
	noteMissing(res, w.missing)
}

// noteMissing says which acks the step waits for.
func noteMissing(res *api.Result, missing []string) {
	if len(missing) > 0 {
		res.Notes = append(res.Notes, "waiting for these acks from a user: "+strings.Join(missing, ", "))
	}
}

// parked refuses the close of a step in a parked plan (STA-7).
func (s *closer) parked(v view) *api.Refusal {
	parked := v.entry.Parked
	if parked == nil {
		return nil
	}
	return &api.Refusal{
		Code:    api.CodeParked,
		Message: fmt.Sprintf("%s was not %s, because the plan is parked: %s", s.command.Step, s.done(), parked.Reason),
		Fix:     []string{"ratchet plan append unpark " + scope.Quote(s.name) + s.flags()},
	}
}

// held refuses, with the code, the close of a step in a plan that a run holds,
// and an ack there from an agent or a tool. A user's ack is allowed, and so is
// the close that it asks for (RUN-2, CON-8).
func (s *closer) held(code api.Code) *api.Refusal {
	by, via := s.command.Caller.By, s.command.Caller.Via
	if s.acking() && by == plan.RoleUser && via == "" {
		return nil
	}
	run, err := s.engine.activeRun(s.file)
	switch {
	case err != nil:
		return &api.Refusal{Code: api.CodeIO, Message: "cannot tell whether a run holds the plan: " + err.Error()}
	case run == nil:
		return nil
	}
	return s.heldRefusal(code, run)
}

func (s *closer) withCloseGuard(code api.Code, refusal **api.Refusal) Engine {
	e := s.engine
	e.writer.Guard = func(ctx context.Context, file string) (func(), error) {
		var release func()
		*refusal, release = s.holdWrite(ctx, file, code)
		return release, nil
	}
	return e
}

func (s *closer) holdWrite(ctx context.Context, file string, code api.Code) (*api.Refusal, func()) {
	if s.acking() && s.command.Caller.By == plan.RoleUser && s.command.Caller.Via == "" {
		return nil, func() {}
	}
	run, release, err := s.engine.holdForWrite(ctx, file)
	if err != nil {
		return lockIO(err), release
	}
	if run == nil {
		return nil, release
	}
	return s.heldRefusal(code, run), release
}

func (s *closer) heldRefusal(code api.Code, run *api.Run) *api.Refusal {
	message := s.command.Step + " was not " + s.done() + ", because a run holds the plan" + holderText(run)
	if s.acking() {
		message += ", and until it ends only a user can give an ack"
	} else {
		message += ", and the run closes the step when the attempt ends"
	}
	return &api.Refusal{Code: code, Message: message}
}

// holdBack takes out of a refusal each command that no output names while a run
// holds the plan, and says in place of a done that the run closes the step
// (RUN-2).
func (s *closer) holdBack(refusal *api.Refusal) {
	if len(refusal.Fix) == 0 {
		return
	}
	if run, err := s.engine.activeRun(s.file); err == nil && run == nil {
		return
	}
	var kept []string
	closes := false
	for _, fix := range refusal.Fix {
		switch {
		case strings.HasPrefix(fix, commandDonePrefix):
			closes = true
		case !restrictedFix(fix):
			kept = append(kept, fix)
		}
	}
	refusal.Fix = kept
	if closes {
		refusal.Message += "; the run closes the step when the attempt ends"
	}
}

func (s *closer) acking() bool { return len(s.names) > 0 }

// done is what a refusal says did not happen to the step.
func (s *closer) done() string {
	if s.acking() {
		return "acked"
	}
	return "closed"
}

// flags are the ones that a command printed for the caller ends with: who it
// said it is, and the scope (STA-3, AGC-7).
func (s *closer) flags() string {
	return s.command.Caller.flags() + s.reading.listing.Flags()
}

func (c Caller) flags() string {
	var flags string
	if c.ByGiven {
		flags = " --by " + string(c.By)
	}
	if via := c.Via; via != "" {
		flags += " --via " + scope.Quote(via)
	}
	return flags
}

// open refuses a step, the one of the index in the view, with a todo that was
// not started (AGC-3).
func (s *closer) open(v view, i int) *api.Refusal {
	var items []api.Item
	var named []string
	for _, todo := range s.step.Todos {
		if todo.State == plan.StateOpen {
			items = append(items, api.Item{ID: todo.ID, Title: todo.Text})
			named = append(named, todo.ID+" ("+todo.Text+")")
		}
	}
	if len(items) == 0 {
		return nil
	}
	refusal := &api.Refusal{
		Code: api.CodeOpenTodos,
		Message: fmt.Sprintf("%s was not closed, because these todos of the step %q are open: %s",
			s.command.Step, s.step.Title, strings.Join(named, ", ")),
		Fix:   []string{commandStartPrefix + s.command.Step + s.flags()},
		Items: items,
	}
	if held, fix := s.startHeld(v, i); held != nil {
		refusal.Message += "; " + held.Message
		refusal.Fix = fix
	}
	return refusal
}

// startHeld returns why a start of the step would be refused, as ratchet start
// says it, and the command that ends the hold, or nil when it would not be.
func (s *closer) startHeld(v view, i int) (*api.Refusal, []string) {
	w := writing{
		engine: s.engine, listing: v.listing, file: s.file, entry: v.entry, name: v.name,
		steps: v.entry.Plan.Steps(),
	}
	held := w.orderFor(i, s.command.Step, true)
	if held == nil || held.Code != api.CodeOutOfOrder {
		// A dependency is ended in its own plan.
		if held == nil {
			return nil, nil
		}
		return held, held.Fix
	}
	// The first step that is not closed has nothing above it to hold it.
	unclosed, _ := w.ahead(i)
	first := w.steps[unclosed[0]]
	ref := strings.TrimSuffix(s.command.Step, s.step.ID) + first.ID + s.flags()
	switch {
	case slices.ContainsFunc(first.Todos, func(t plan.Todo) bool { return t.State == plan.StateOpen }):
		return held, []string{commandStartPrefix + ref}
	// Only a user can give an ack.
	case v.entry.Report.Steps[unclosed[0]].State == status.StateWaitingForAcks:
		return held, held.Fix
	}
	return held, []string{commandDonePrefix + ref}
}

// mistyped refuses a step whose section has a line that looks like a checkbox
// and is no todo, since nothing tracks what it says (FMT-6).
func (s *closer) mistyped(p *plan.Plan, step plan.Section) *api.Refusal {
	end := math.MaxInt
	for _, section := range p.Sections {
		if section.Line > step.Line {
			end = section.Line
			break
		}
	}
	var lines []string
	first := 0
	for _, f := range p.Findings {
		if f.Code == api.FindingCodeUnknownMark && f.Line > step.Line && f.Line < end {
			first = cmp.Or(first, f.Line)
			lines = append(lines, fmt.Sprintf("line %d: %s", f.Line, f.Message))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return &api.Refusal{
		Code: api.CodeUnknownMark,
		Message: fmt.Sprintf("%s was not closed, because the step %q has lines that look like todos and are not: %s",
			s.command.Step, step.Title, strings.Join(lines, "; ")),
		Fix:  []string{"ratchet check " + scope.Quote(s.name) + s.reading.listing.Flags()},
		Line: first,
	}
}

// check runs the step's gate, with no lock held (CON-6).
func (s *closer) check(ctx context.Context) (*GateCheck, error) {
	workspace := s.reading.listing.Workspace
	return s.engine.CheckGate(ctx, GateRequest{
		Plan: s.plan, Step: s.step, File: s.file, Workspace: workspace, Via: s.command.Caller.Via,
		Reuse: true, Env: s.command.Env, Starter: s.engine.host(s.command.Env), Output: s.command.Output,
		Log: gateLog(workspace, s.plan, s.file, s.step, s.command.Caller),
	})
}

// write is the one write of a close (CON-4). It reads the content that it
// replaces, so that what other processes did while the gate ran is seen
// (CON-6).
func (s *closer) write(content []byte, check *GateCheck, hook error, runRefusal *api.Refusal, w *written) ([]byte, error) {
	v, i, err := s.current(content)
	if err != nil {
		return nil, err
	}
	steps := v.entry.Plan.Steps()
	state := v.entry.Report.Steps[i]

	finish := true
	switch {
	// A park refuses every change of a todo (STA-7).
	case s.parked(v) != nil:
		w.refusal, finish = s.parked(v), false
	case state.State == status.StateClosed:
		w.elsewhere, finish = true, false
	default:
		w.refusal = cmp.Or(runRefusal, s.edited(v, steps[i], state), s.mistyped(v.entry.Plan, steps[i]))
	}
	switch {
	case w.refusal != nil:
	case !check.Passed:
		w.refusal = gateFailed(s.step, check, commandDonePrefix+s.command.Step+s.flags())
	case w.elsewhere:
	default:
		// The rows that this gate appends are not among these (GATE-7).
		if _, holds := check.Still(v.entry.Plan.Rows); !holds {
			w.refusal = s.changed()
		}
	}
	if w.refusal == nil && hook != nil && !errors.As(hook, &w.refusal) {
		w.refusal = &api.Refusal{Code: api.CodeIO, Message: hook.Error()}
	}
	// The refusals of GATE-5 are applied again to the plan as it is now.
	var add []string
	if s.acking() && w.refusal == nil {
		add, _, w.refusal = s.admit(v, i)
	}

	var edits []plan.Edit
	if finish {
		for _, todo := range steps[i].Todos {
			// One that was started while the gate ran is not the worker's to
			// call done (CON-6).
			if todo.State == plan.StateInProgress && slices.ContainsFunc(s.step.Todos, func(t plan.Todo) bool {
				return t.ID == todo.ID && t.State == plan.StateInProgress
			}) {
				edits = append(edits, plan.FinishTodo(todo.ID))
				w.finished = append(w.finished, todo)
			}
		}
	}
	rows := check.Rows
	if w.refusal == nil && !w.canceled {
		rows = slices.Concat(rows, s.ackRows(add))
	}
	if len(rows) > 0 {
		edits = append(edits, plan.AppendRows(rows...))
	}
	next, err := plan.Compose(edits...).Apply(content)
	if err != nil {
		return nil, err
	}

	made := stepStatus(s.name, next, i)
	w.status = made.State
	w.acks, w.missing = closeAcks(made)
	missing := w.missing
	w.missing = nil
	if w.refusal != nil || w.canceled || w.elsewhere {
		return next, nil
	}

	row := plan.Row{
		At: s.engine.now().UTC().Truncate(time.Second), Event: plan.EventClose, By: plan.RoleRatchet,
		Via: s.command.Caller.Via, Step: s.step.ID, Title: s.step.Title,
		Relied: check.Relied, Trees: check.Trees, Acks: w.acks.Given,
	}
	want := status.StateClosed
	if len(missing) > 0 {
		row.Event, row.Acks, want = plan.EventChecked, nil, status.StateWaitingForAcks
		w.missing = missing
		if made.State == status.StateWaitingForAcks && len(check.Rows) == 0 && sameTrees(next, s.step.ID, check.Trees) {
			return next, nil
		}
	}
	next, err = plan.AppendRows(row).Apply(next)
	if err != nil {
		return nil, err
	}
	// A row that STA-14 does not take as backed would close nothing, and the
	// command would say that it had.
	if w.status = stepStatus(s.name, next, i).State; w.status != want {
		return nil, errors.New(fmt.Sprintf("nothing was written, because the %s row of %s would leave it %s",
			row.Event, s.step.ID, w.status))
	}
	return next, nil
}

// current reads the plan as the content that a write replaces has it, and
// finds the step, by the index that it has there.
func (s *closer) current(content []byte) (view, int, error) {
	r := s.reading
	v, err := r.current(s.index, content)
	if err != nil {
		return view{}, 0, err
	}
	if refusal := v.unreadable(); refusal != nil {
		return view{}, 0, refusal
	}
	// Its steps have other IDs, so this is said before a step is looked for.
	if found := r.entries[s.index].Plan.ScopeID(); found != "" && v.entry.Plan.ScopeID() != found {
		return view{}, 0, r.otherPlan(s.index, found)
	}
	i := slices.IndexFunc(v.entry.Plan.Steps(), func(step plan.Section) bool { return step.ID == s.step.ID })
	if i < 0 {
		return view{}, 0, &api.Refusal{
			Code: api.CodeIDChanged,
			Message: s.step.ID + " is not in the plan any more, so it was not " + s.done() + "; " +
				"its title may have been edited, which changes its ID",
			Fix:  []string{"ratchet list " + scope.Quote(s.name) + v.listing.Flags()},
			Path: s.name,
		}
	}
	return v, i, nil
}

// closeAcks are the acks of a step and those given, and the names of those
// that are not.
func closeAcks(step status.Step) (acks api.CloseAcks, missing []string) {
	declared, _ := step.Acks()
	// The lists are of JSON, so they are empty and not null.
	acks = api.CloseAcks{Declared: []string{}, Given: []string{}}
	for _, a := range declared {
		acks.Declared = append(acks.Declared, a.Name)
		if a.Given == nil {
			missing = append(missing, a.Name)
			continue
		}
		acks.Given = append(acks.Given, a.Name)
	}
	return acks, missing
}

// stepStatus is the status of the step of the index in the content.
func stepStatus(name string, content []byte, i int) status.Step {
	return status.Set([]status.File{{Path: name, Content: content}})[0].Report.Steps[i]
}

// sameTrees reports a latest checked row of the step that has the fingerprints.
func sameTrees(content []byte, step string, trees map[string]*string) bool {
	for _, row := range slices.Backward(plan.Parse(content).Rows) {
		if row.Step == step && row.Event == plan.EventChecked {
			return len(status.Differing(row.Trees, trees)) == 0
		}
	}
	return false
}

func (s *closer) changed() *api.Refusal {
	return &api.Refusal{
		Code:    api.CodeGateEdited,
		Message: s.command.Step + " was not " + s.done() + ": " + planChanged,
		Fix:     []string{commandDonePrefix + s.command.Step + s.flags()},
		Items:   []api.Item{{ID: s.step.ID, Title: s.step.Title}},
	}
}

// edited refuses a close of a step that is not what its gate ran for: its
// commands or acks differ, a todo was added or had its mark changed, or it was
// reopened. For an ack, so is a step with a gate that failed since, as the ack
// was given for what came before (CON-6, GATE-5).
func (s *closer) edited(v view, now plan.Section, state status.Step) *api.Refusal {
	commands, err := state.Gate()
	if err != nil {
		var unreadable *status.Unreadable
		var refusal *api.Refusal
		if errors.As(err, &unreadable) && errors.As(gateRefusal(v, err), &refusal) {
			return refusal
		}
		return s.changed()
	}
	declared, _ := state.Acks()
	var acks []plan.Ack
	for _, a := range declared {
		// An ack that moved down the file is the same one.
		ack := a.Ack
		ack.Line = 0
		acks = append(acks, ack)
	}
	before := slices.Clone(s.acks)
	for i := range before {
		before[i].Line = 0
	}
	if !slices.Equal(commands, s.gate) || !slices.Equal(acks, before) {
		return s.changed()
	}
	for _, todo := range now.Todos {
		if !slices.ContainsFunc(s.step.Todos, func(t plan.Todo) bool { return t.ID == todo.ID && t.State == todo.State }) {
			return s.changed()
		}
	}
	reopens := func(p *plan.Plan) int {
		n := 0
		for _, row := range p.Rows {
			if row.Event == plan.EventReopen && row.Step == s.step.ID {
				n++
			}
		}
		return n
	}
	if reopens(v.entry.Plan) > reopens(s.plan) ||
		s.acking() && status.Voids(v.entry.Plan.Rows, s.step.ID) > status.Voids(s.plan.Rows, s.step.ID) {
		return s.changed()
	}
	return nil
}

// stepAlone refuses a step given to done with other IDs (AGC-2).
func (e Engine) stepAlone(q scope.Request, ids []string, caller Caller) error {
	r, err := e.open(q)
	if err != nil {
		return err
	}
	var todos, steps []string
	for _, id := range ids {
		if IsStepID(id) {
			steps = append(steps, id)
			continue
		}
		todos = append(todos, id)
	}
	refusal := &api.Refusal{
		Code:    api.CodeStepAlone,
		Message: "a step is closed on its own, so give done one step, or todos, and nothing was changed",
	}
	if len(todos) > 0 {
		refusal.Fix = append(refusal.Fix, commandDonePrefix+quoteAll(todos)+caller.flags()+r.listing.Flags())
	}
	runCloses := false
	for _, step := range steps {
		if item, err := r.lookup("done", step, true); err == nil {
			run, err := e.activeRun(r.listing.Plans[item.plan].File)
			if err != nil {
				return lockIO(err)
			}
			if run != nil {
				runCloses = true
				continue
			}
		}
		refusal.Fix = append(refusal.Fix, commandDonePrefix+scope.Quote(step)+caller.flags()+r.listing.Flags())
	}
	if runCloses {
		refusal.Message += "; the run closes the step when the attempt ends"
	}
	return refusal
}
