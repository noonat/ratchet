// Package engine does each operation that a caller of Ratchet asks for, and
// returns it as the types of api. It writes to no terminal and takes what it
// needs of the process from its caller (ENG-2).
package engine

import (
	"cmp"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// Engine does the operations. Its zero value knows of no run.
type Engine struct {
	// Git returns the git that Check asks about a "logs" folder, and that
	// CheckGate takes fingerprints with. It is called only when there is
	// something to ask.
	Git func() (git.Git, error)
	// Run returns the run that holds the plan in the file, and nil when none
	// does. An error says that it cannot be told.
	Run func(file string) (*api.Run, error)
	// RunLocks coordinates manual writes with a run on this machine.
	RunLocks *RunLocks
	// writer writes the files that are changed. Only a test sets it.
	writer files.Writer
	// starter starts the commands of a gate, and is gate.Host when nil. Only a
	// test sets it.
	starter gate.Starter
	// CancelLimit is how long CheckGate still waits for git after a cancel. Zero
	// means 10 seconds.
	CancelLimit time.Duration
	// Random is read for a new plan's ID, and is crypto/rand's when nil.
	Random io.Reader
	// Now gives the time of a row, and is time.Now when nil.
	Now func() time.Time
}

// Shown is what a text view shows for a plan beside its document: STA-6's word
// and flags, which no JSON carries.
type Shown struct {
	// Group is the plan's group as far as its front matter could be read, which
	// places a plan that cannot be read among the others.
	Group string
	// Word is the plan's status label.
	Word status.Word
	// Flags are the status annotations for the plan.
	Flags []status.Flag
}

// view is one plan of a scope, computed once for every output of it.
type view struct {
	listing *scope.Listing
	found   *scope.Found
	entry   *status.Entry
	// name is what output calls the plan, which names it in a command.
	name string
	run  *api.Run
}

// reading is the scope of one operation.
type reading struct {
	listing *scope.Listing
	// request is what the scope was listed by, for listing it again.
	request scope.Request
	entries []status.Entry
	// warnings say what could not be read and did not stop the operation.
	warnings []string
	engine   Engine
	// lockFailed stops the warning about a run lock from being repeated.
	lockFailed bool
}

func (e Engine) open(q scope.Request) (*reading, error) {
	listing, err := scope.Open(q)
	if err != nil {
		return nil, err
	}
	return &reading{
		listing: listing, request: q, entries: listing.Status(), warnings: listing.Warnings, engine: e,
	}, nil
}

// workspace returns the path of the workspace file, and "" with none.
func (r *reading) workspace() string {
	if r.listing.Workspace == nil {
		return ""
	}
	return r.listing.Workspace.Path
}

func (r *reading) view(i int) view {
	v := view{listing: r.listing, found: r.listing.Plans[i], entry: &r.entries[i]}
	v.name = r.listing.Name(v.found)
	run, err := r.engine.activeRun(v.found.File)
	switch {
	case err == nil:
		v.run = run
	case !r.lockFailed:
		r.lockFailed = true
		r.warnings = append(r.warnings, "cannot tell whether a run holds a plan: "+err.Error())
	}
	return v
}

// named returns the view of the plan that the name is for, which has to be
// readable.
func (r *reading) named(name string) (view, error) {
	found, err := r.listing.Plan(name)
	if err != nil {
		return view{}, err
	}
	for i, f := range r.listing.Plans {
		if f == found {
			v := r.view(i)
			if refusal := v.unreadable(); refusal != nil {
				return view{}, refusal
			}
			return v, nil
		}
	}
	return view{}, errors.New("the plan that was found is not in the scope")
}

// check returns the command that lists what is wrong with the plan. It takes
// the plan's path, since a name that is no path would check nothing.
func (v view) check() []string {
	path := v.found.Path
	// A path that starts with - would be read as a flag, so it is given from the
	// root.
	if strings.HasPrefix(path, "-") {
		path = v.found.File
	}
	return []string{"ratchet check " + scope.Quote(path) + v.listing.Flags()}
}

// unreadable returns why the plan has no status, and nil when it has one.
func (v view) unreadable() *api.Refusal {
	if v.entry.Err == nil {
		return nil
	}
	refusal := &api.Refusal{Code: api.CodeUnreadablePlan, Message: v.entry.Err.Error(), Path: v.found.Path, Fix: v.check()}
	// A duplicate is said before an error of the file, which could be corrected
	// and still leave neither copy workable.
	for _, f := range v.entry.Findings {
		if f.Code == api.FindingCodeDuplicatePlanID {
			refusal.Code, refusal.Message, refusal.Line = api.CodeDuplicatePlanID, f.Message, f.Line
			return refusal
		}
	}
	var unreadable *status.Unreadable
	if errors.As(v.entry.Err, &unreadable) {
		refusal.Message, refusal.Line = problemsText(unreadable.Problems)
	}
	return refusal
}

// shownProblems is how many of a file's problems one message holds, which keeps
// a plan with many bad rows from filling a listing.
const shownProblems = 4

// problemsText returns the first problems in one message, and the first one's
// line, which the message of the first leaves out. More than the first are
// given, because the one that says how to fix the file is not always first.
func problemsText(problems []plan.Problem) (message string, line int) {
	message = problems[0].Message
	for _, p := range problems[1:min(len(problems), shownProblems)] {
		message += fmt.Sprintf("; line %d: %s", p.Line, p.Message)
	}
	if more := len(problems) - shownProblems; more > 0 {
		message += fmt.Sprintf(" (and %d more in this file)", more)
	}
	return message, problems[0].Line
}

// title is the plan's title, and its file name without one (FMT-3).
func title(p *plan.Plan, file string) string {
	if p.Title != "" {
		return p.Title
	}
	return path.Base(file)
}

// summary is the plan's line of the overview.
func (v view) summary() api.PlanSummary {
	summary := api.PlanSummary{Path: v.name}
	if refusal := v.unreadable(); refusal != nil {
		summary.Error = refusal
		return summary
	}
	p, e := v.entry.Plan, v.entry
	facts := &api.PlanFacts{
		ID: p.ID, Title: title(p, v.found.Within), Priority: string(p.Priority), Group: p.Group,
		Approval: e.Approval.String(), Work: e.Work.String(),
		StepCounts: api.StepCounts{Total: len(e.Report.Steps)},
		WaitingOn:  []api.Dependency{}, ReadyToLand: e.ReadyToLand, Warnings: []api.Warning{},
		Detached: len(e.Report.Detached), Run: v.run,
	}
	for _, step := range e.Report.Steps {
		if step.State == status.StateClosed {
			facts.StepCounts.Closed++
		}
		if step.Blocked != nil {
			facts.Blocked++
		}
		if len(step.Ahead) > 0 {
			facts.StartedAhead++
		}
	}
	for _, d := range e.Waiting() {
		facts.WaitingOn = append(facts.WaitingOn, dependency(d))
	}
	if p.Title == "" {
		facts.Warnings = append(facts.Warnings, api.Warning{
			Code: api.FindingCodeTitleMissing, Message: "the plan has no title: give it a # heading above its first step",
		})
	}
	for _, f := range e.Findings {
		facts.Warnings = append(facts.Warnings, api.Warning{Code: f.Code, Message: f.Message, Line: f.Line})
	}
	summary.PlanFacts = facts
	return summary
}

func dependency(d status.Dependency) api.Dependency {
	result := api.Dependency{Entry: d.ID, Met: d.State == status.DependencyStateMet}
	if d.State == status.DependencyStateUnresolved {
		result.Reason = cmp.Or(d.Reason, "no plan has this ID")
		return result
	}
	name := d.Title
	if name == "" {
		name = path.Base(d.Path)
	}
	result.ID, result.Title = d.ID, &name
	switch {
	case d.State == status.DependencyStateParked:
		result.ParkedReason = d.Reason
	// A plan that cannot be read, or that a finding holds back, can have every
	// step closed, so counts would say that nothing is left to wait for.
	case d.State == status.DependencyStateWaiting && d.Reason != "":
		result.Reason = d.Reason
		return result
	}
	result.Closed, result.BeforeLanding = &d.Closed, &d.BeforeLanding
	return result
}

func (v view) shown() Shown {
	word, flags := v.entry.Show(v.run != nil)
	return Shown{Group: v.entry.Plan.Group, Word: word, Flags: flags}
}

// stamp writes a time as the record does, and "" for none.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// joined puts the parts of a reason on one line.
func joined(parts []string) string { return strings.Join(parts, "; ") }
