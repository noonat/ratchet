package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

const commandGatePrefix = "ratchet gate "

// GateLine is one line of a gate's output, or of Ratchet's own narration. Its
// Command is the command's number in the gate, from 1, and 0 for narration, its
// Stream is "out", "err" or "ratchet", and its Text has no line ending and is
// safe to write to a terminal. It is an alias, so that a program outside this
// module can write a function that takes one (ENG-2).
type GateLine = gate.Line

// GateCommand is one ratchet gate (GATE-6).
type GateCommand struct {
	// Step is the ID of the step, which can be given with its plan's ID.
	Step   string
	Caller Caller
	// Env is the environment that the commands of the gate inherit (ENG-2).
	Env []string
	// Output, when set, gets each line of the gate's output as it arrives.
	Output func(GateLine)
}

// GateReport is what RunGate did.
type GateReport struct {
	Document api.GateResult
	// Title is the step's heading.
	Title string
	// Plan is the name of the plan whose record the gate changed.
	Plan string
	// Notices say what did not stop the gate.
	Notices []string
	// Failures are why the command did not succeed, to be said after the
	// document: the rows that could not be written, a cancel, or what failed the
	// gate.
	Failures []error
}

// gating is one RunGate and the step that it is for.
type gating struct {
	engine  Engine
	command GateCommand
	reading *reading
	// index is the plan's in the reading.
	index int
}

// RunGate runs a step's gate without looking at its todos or acks, records the
// commands that ran to an end, and closes nothing (GATE-6). No lock is held
// while the commands run (CON-6), so the rows are added to the plan as it is
// afterwards. An error is what stopped the gate before a command ran.
func (e Engine) RunGate(ctx context.Context, q scope.Request, c GateCommand) (*GateReport, error) {
	if !utf8.ValidString(c.Caller.Via) {
		return nil, usageRefusal("the name given with --via is not valid UTF-8 text")
	}
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	g := &gating{
		engine:  e,
		command: c,
		reading: r,
	}
	step, err := g.resolve()
	if err != nil {
		return nil, err
	}
	return g.run(ctx, step)
}

// resolve finds the step that the command was given, and refuses what has no
// gate to run.
func (g *gating) resolve() (plan.Section, error) {
	r, written := g.reading, g.command.Step
	found, err := r.lookup("gate", written, true)
	if err != nil {
		return plan.Section{}, err
	}
	v := r.view(found.plan)
	steps := v.entry.Plan.Steps()
	i := slices.IndexFunc(steps, func(s plan.Section) bool {
		if found.kind == api.ItemKindStep {
			return s.ID == found.id
		}
		return slices.ContainsFunc(s.Todos, func(t plan.Todo) bool { return t.ID == found.id })
	})
	if i < 0 {
		return plan.Section{}, errors.New("the item that was found is not in its plan")
	}
	step := steps[i]
	g.index = found.plan
	if found.kind == api.ItemKindTodo {
		qualified := strings.TrimSuffix(written, found.id) + step.ID
		return plan.Section{}, &api.Refusal{
			Code: api.CodeGateOnTodo,
			Message: fmt.Sprintf("gate takes the ID of a step, which starts with %s, and %s is the ID of a todo of the step %q",
				stepPrefix, written, step.Title),
			Fix:   []string{commandGatePrefix + qualified + r.listing.Flags()},
			Items: []api.Item{{ID: step.ID, Title: step.Title}},
		}
	}
	if parked := v.entry.Parked; parked != nil {
		refusal := &api.Refusal{
			Code:    api.CodeParked,
			Message: fmt.Sprintf("the gate of %s was not run, because the plan is parked: %s", written, parked.Reason),
			Fix:     []string{"ratchet plan append unpark " + scope.Quote(v.name) + r.listing.Flags()},
			Path:    v.name,
		}
		if v.run != nil {
			refusal.Fix = nil
		}
		return plan.Section{}, refusal
	}
	return step, nil
}

// run runs the gate and writes its rows.
func (g *gating) run(ctx context.Context, step plan.Section) (*GateReport, error) {
	r := g.reading
	v := r.view(g.index)
	p, file, workspace := v.entry.Plan, v.found.File, r.listing.Workspace

	q := GateRequest{
		Plan: p, Step: step, File: file, Workspace: workspace, Via: g.command.Caller.Via,
		Env: g.command.Env, Starter: g.engine.host(g.command.Env), Output: g.command.Output,
		Log: gateLog(workspace, p, file, step, g.command.Caller),
	}
	check, err := g.engine.CheckGate(ctx, q)
	if err != nil {
		return nil, gateRefusal(v, err)
	}

	report := &GateReport{
		Document: api.GateResult{Workspace: r.workspace(), Step: step.ID, Passed: check.Passed, Gates: check.Runs},
		Title:    step.Title,
		Notices:  slices.Concat(r.warnings, gateNotices(check)),
	}
	if len(check.Rows) > 0 {
		if err := g.record(ctx, file, step.ID, check.Rows); err != nil {
			failure := unrecorded(v.name, err)
			report.Failures = append(report.Failures, failure)
			errors.As(failure, &report.Document.Error)
		} else {
			report.Plan = v.name
		}
	}
	switch {
	case check.Canceled:
		report.Failures = append(report.Failures,
			errors.New("the gate was canceled, and a command that was canceled is not recorded"))
	case !check.Passed:
		refusal := gateFailed(step, check, commandGatePrefix+g.command.Step+r.listing.Flags())
		report.Failures = append(report.Failures, refusal)
		// Why the results are not recorded says more than the gates do.
		if report.Document.Error == nil {
			report.Document.Error = refusal
		}
	}
	return report, nil
}

// host starts the commands of a gate, which inherit env (ENG-2).
func (e Engine) host(env []string) gate.Starter {
	if e.starter != nil {
		return e.starter
	}
	return gate.Host{Env: env}
}

// gateLog is the log of one run of a step's gate, and nil where the workspace
// keeps none (GATE-16).
func gateLog(workspace *scope.Workspace, p *plan.Plan, file string, step plan.Section, caller Caller) *gate.Log {
	if workspace == nil || workspace.Logs() == "" {
		return nil
	}
	return &gate.Log{
		Folder: workspace.Logs(), Days: workspace.File.Workspace.LogDays,
		PlanID: p.ID, PlanPath: file, StepID: step.ID, StepTitle: step.Title,
		By: string(caller.By), Via: caller.Via,
		// The process that holds the log's lock is this one.
		PID: os.Getpid(),
	}
}

// gateNotices say what did not stop a gate.
func gateNotices(check *GateCheck) []string {
	var notices []string
	for _, c := range check.Runs {
		// The runs of a gate share one log.
		if c.LogError != "" {
			notices = append(notices, "the gate's log is incomplete: "+c.LogError)
			break
		}
	}
	for _, repo := range slices.Sorted(maps.Keys(check.Unfingerprinted)) {
		notices = append(notices, "no fingerprint of the repository "+repo+
			" was taken, so no pass of this gate is reused: "+check.Unfingerprinted[repo])
	}
	return notices
}

// gateRefusal gives an error of a gate that is unknown the refusal of it.
func gateRefusal(v view, err error) error {
	var unreadable *status.Unreadable
	if !errors.As(err, &unreadable) {
		return err
	}
	refusal := &api.Refusal{Code: api.CodeUnreadableBlock, Path: v.name, Fix: v.check()}
	refusal.Message, refusal.Line = problemsText(unreadable.Problems)
	return refusal
}

// record appends the rows to the plan as it is once the lock is held. The step
// can be closed by then, its todos or its gate edited, or the plan parked, and
// the rows are written all the same, because the commands did run. A step that
// is gone, which a retitle does too, leaves the rows with nothing to be of. A
// cancel does not stop the write at once, since the commands that ended before
// it have rows (STA-2).
func (g *gating) record(ctx context.Context, file, step string, rows []plan.Row) error {
	limited, stop := withGrace(ctx, cmp.Or(g.engine.CancelLimit, defaultCancelLimit))
	defer stop()
	r := g.reading
	return g.engine.change(limited, r, file, false, func(content []byte) ([]byte, error) {
		v, err := r.current(g.index, content)
		if err != nil {
			return nil, err
		}
		if refusal := v.unreadable(); refusal != nil {
			return nil, refusal
		}
		// Its steps have other IDs, so this is said before a step is looked for.
		if found := r.entries[g.index].Plan.ScopeID(); found != "" && v.entry.Plan.ScopeID() != found {
			return nil, r.otherPlan(g.index, found)
		}
		// AppendRows refuses a step that is gone, and names no command.
		if !slices.ContainsFunc(v.entry.Plan.Steps(), func(s plan.Section) bool { return s.ID == step }) {
			return nil, &api.Refusal{
				Code:    api.CodeIDChanged,
				Message: step + " is not in the plan any more; its title may have been edited, which changes its ID",
				Fix:     []string{"ratchet list " + scope.Quote(v.name) + v.listing.Flags()},
				Path:    v.name,
			}
		}
		return plan.AppendRows(rows...).Apply(content)
	})
}

// unrecorded says of a write that failed what became of the gate's results.
func unrecorded(name string, err error) error {
	// The plan holds the rows, and only its folder could not be flushed.
	if unflushed := (*UnflushedError)(nil); errors.As(err, &unflushed) {
		return err
	}
	said := &api.Refusal{Code: api.CodeIO, Message: err.Error()}
	if refusal := (*api.Refusal)(nil); errors.As(err, &refusal) {
		one := *refusal
		said = &one
	}
	said.Message = "the gate's commands ran, and their results are not in the plan's record: " + said.Message
	if said.Path == "" {
		said.Path = name
	}
	return said
}

// gateFailed is the refusal of a gate that did not pass, which the command
// again runs once more.
func gateFailed(step plan.Section, check *GateCheck, again string) *api.Refusal {
	refusal := &api.Refusal{
		Code: api.CodeGateFailed,
		Fix:  []string{again},
	}
	var said []string
	for _, run := range check.Runs {
		ownFailure := run.Outcome == api.OutcomeTimedOut ||
			run.Outcome == api.OutcomeFailed && (run.Exit == nil || *run.Exit != 0)
		if !ownFailure {
			continue
		}
		refusal.Items = append(refusal.Items, api.Item{Title: run.Command + " (" + run.Repo + ", " + run.Dir + ")", Path: run.Log})
	}
	if len(refusal.Items) > 0 {
		said = append(said, fmt.Sprintf("the gate of the step %q failed", step.Title))
	}
	var changes []string
	for _, c := range check.Changed {
		switch {
		case c.Unfingerprinted != "":
			said = append(said, "no fingerprint of the repository "+c.Repo+" could be taken both before and after "+
				"the commands ran, so whether its files stayed as they were cannot be told, and no command passed: "+
				c.Unfingerprinted)
		case len(c.Paths) > 0:
			changes = append(changes, c.Repo+" ("+strings.Join(c.Paths, ", ")+")")
		default:
			changes = append(changes, c.Repo)
		}
	}
	if len(changes) > 0 {
		said = append(said, "files changed while the gate ran, so no command passed: "+strings.Join(changes, ", ")+
			"; a file that a gate writes on every run belongs in .gitignore")
	}
	refusal.Message = strings.Join(said, "; ")
	return refusal
}
