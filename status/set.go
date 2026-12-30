package status

import (
	"slices"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// File is the content of a file, and the path to report it by. Nothing is read
// from the path, so the content can come from anywhere, such as a git commit
// (ENG-2).
type File struct {
	// Path is the name used to report findings about this file.
	Path string
	// Content is the source read as a potential plan.
	Content []byte
}

// Entry is the status of one plan of a set.
type Entry struct {
	// Path is the name used to report this entry.
	Path string
	// Plan is the parsed content of the entry.
	Plan *plan.Plan

	// Err is why the plan has no status. With it, every field from Report to
	// BeforeLanding is zero.
	Err error
	// Report holds the steps and detached record rows of the plan.
	Report *Report
	// Approval compares the current plan with its last approval.
	Approval Approval
	// Work is the plan's progress independent of its approval.
	Work Work
	// Parked is the park row that applies, or nil.
	Parked *plan.Row
	// ReadyToLand is set when every step above the first after-landing step is
	// closed (ORD-6). A plan with no step is not, and neither is one with a
	// finding that makes its steps or todos unreliable (ORD-9).
	ReadyToLand bool
	// Closed counts the closed steps before the first after-landing step.
	Closed int
	// BeforeLanding counts all steps before the first after-landing step.
	BeforeLanding int
	// unreliable is the first such finding, or nil.
	unreliable *plan.Finding

	// Dependencies are the entries of depends_on, each one once (ORD-9).
	Dependencies []Dependency
	// Findings are those of ratchet check that the content of the set shows, by
	// line. A line of 0 is a finding about the whole file.
	Findings []plan.Finding
}

// Set computes the status of the plans among the files. Dependencies are looked
// up among them, so they are the scope (DIS-1). A file that is not a plan is
// left out.
func Set(files []File) []Entry {
	var entries []Entry
	for _, file := range files {
		if p := plan.Parse(file.Content); p.IsPlan {
			entries = append(entries, read(file.Path, p))
		}
	}

	// byID holds the indexes of the entries with each ID. Two files with one ID
	// cannot be told apart, so neither counts as the plan of that ID (ID-2).
	byID := map[string][]int{}
	for i, e := range entries {
		if id := e.Plan.ScopeID(); id != "" {
			byID[id] = append(byID[id], i)
		}
	}
	// The plan's own findings come first, since whether it meets a dependency
	// depends on them.
	for i := range entries {
		entries[i].findOwn()
		entries[i].judge()
	}
	// Neither of two files with one ID can be worked, so neither has a status.
	for _, found := range byID {
		for _, i := range found {
			if len(found) > 1 {
				entries[i].fail(errDuplicate)
			}
		}
	}
	met := map[string]bool{}
	for id, found := range byID {
		met[id] = len(found) == 1 && entries[found[0]].meets()
	}
	for i := range entries {
		e := &entries[i]
		if e.Report != nil {
			// A plan's dependency on itself is never met.
			own := e.Plan.ScopeID()
			self := met[own]
			met[own] = false
			e.Report.markAhead(e.Plan.Rows, met)
			met[own] = self
		}
		e.Dependencies = dependencies(entries, byID, e)
	}
	findDuplicates(entries, byID)
	findBadDependencies(entries, byID)
	findNearGroups(entries)
	for i := range entries {
		slices.SortStableFunc(entries[i].Findings, byLine)
	}
	return entries
}

var errDuplicate = errors.New("another file has the same plan ID")

// fail takes the entry's status away, for the reason given unless it has one
// already.
func (e *Entry) fail(err error) {
	if e.Err == nil {
		*e = Entry{Path: e.Path, Plan: e.Plan, Err: err, Findings: e.Findings}
	}
}

// read computes what a plan's status does not take from other plans.
func read(path string, p *plan.Plan) Entry {
	e := Entry{Path: path, Plan: p}
	report, err := readSteps(p)
	if err != nil {
		e.Err = err
		return e
	}
	// Parse refuses every plan that has no hash, so this is not expected.
	hashes, err := Hash(p)
	if err != nil {
		e.Err = err
		return e
	}
	e.Report = report
	e.Approval = approval(p.Rows, hashes)
	e.Work, e.Parked = work(p, report)
	e.ReadyToLand, e.Closed, e.BeforeLanding = landing(report.Steps)
	return e
}
