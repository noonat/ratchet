package engine

import (
	"cmp"
	"slices"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// Filter says which plans the overview shows.
type Filter struct {
	// All shows the finished and the parked plans.
	All bool
	// Group limits the view to plans in the named group when set.
	Group string
	// Priority hides plans below the given priority when set.
	Priority plan.Priority
}

// Overview is the overview of a scope (STA-10).
type Overview struct {
	// Overview is the scope data shared by JSON and text views.
	api.Overview
	// Shown holds the word and flags for each entry in Plans.
	Shown []Shown
	// Lines holds each InProgress todo's text with its original line breaks.
	Lines [][]string
	// Flags are the scope flags that a printed command repeats (AGC-7).
	Flags string
	// Notices are warnings for standard error.
	Notices []string
}

// entry is a plan of the overview with what orders it.
type entry struct {
	view
	summary api.PlanSummary
}

// Overview returns the plans of the scope, by group, priority and path.
func (e Engine) Overview(q scope.Request, filter Filter) (*Overview, error) {
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	result := &Overview{Overview: api.Overview{
		InProgress: []api.InProgress{}, Plans: []api.PlanSummary{}, Workspace: r.workspace(),
	}}
	var shown []entry
	for i, found := range r.listing.Plans {
		if !found.InScope {
			continue
		}
		v := r.view(i)
		one := entry{view: v, summary: v.summary()}
		facts := one.summary.PlanFacts
		open := facts == nil || facts.Work != workFinished && facts.Work != workParked
		// Every open plan is counted, shown or not (AGC-13). The filter is
		// applied before --all, so that the finished and parked counts are of
		// plans that --all would show.
		if open {
			result.Open++
		}
		switch {
		case !filter.keeps(v):
			result.Hidden.Filtered++
		case !open && !filter.All:
			if facts.Work == workParked {
				result.Hidden.Parked++
			} else {
				result.Hidden.Finished++
			}
		default:
			shown = append(shown, one)
		}
	}
	slices.SortStableFunc(shown, func(a, b entry) int {
		return cmp.Or(
			lastIfEmpty(a.entry.Plan.Group, b.entry.Plan.Group),
			lastIfEmpty(string(a.entry.Plan.Priority), string(b.entry.Plan.Priority)),
		)
	})
	for _, one := range shown {
		result.Plans = append(result.Plans, one.summary)
		result.Shown = append(result.Shown, one.shown())
		if one.summary.PlanFacts == nil {
			continue
		}
		for _, step := range one.entry.Plan.Steps() {
			for _, todo := range step.Todos {
				if todo.State == plan.StateInProgress {
					result.InProgress = append(result.InProgress, api.InProgress{
						Plan: one.name, Step: step.ID, StepTitle: step.Title, Todo: todo.ID, Text: todo.Text,
					})
					result.Lines = append(result.Lines, todo.Lines)
				}
			}
		}
	}
	result.Flags, result.Notices = r.listing.Flags(), r.warnings
	return result, nil
}

// lastIfEmpty orders two names, with no name after every name.
func lastIfEmpty(a, b string) int {
	if a == "" || b == "" {
		return cmp.Compare(len(b), len(a))
	}
	return cmp.Compare(a, b)
}

// keeps reports whether the filter's group and priority let the plan be shown.
// A plan that cannot be read, or has a step block that cannot, or has a todo in
// progress is never left out (AGC-12).
func (f Filter) keeps(v view) bool {
	p := v.entry.Plan
	switch {
	case v.entry.Err != nil || slices.ContainsFunc(v.entry.Findings, func(finding plan.Finding) bool {
		return finding.Code == api.FindingCodeUnreadableBlock
	}):
		return true
	case slices.ContainsFunc(p.Steps(), func(s plan.Section) bool {
		return slices.ContainsFunc(s.Todos, func(t plan.Todo) bool { return t.State == plan.StateInProgress })
	}):
		return true
	case f.Group != "" && p.Group != f.Group:
		return false
	}
	// The levels are in order, and a plan with none is below them all.
	return f.Priority == "" || p.Priority != "" && p.Priority <= f.Priority
}
