package status

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/markdown"
	"github.com/noonat/ratchet/plan"
)

// unreliableSteps are the findings about a plan's own content that make its
// steps or todos unreliable, so that with one it meets no dependency (ORD-9).
var unreliableSteps = []api.FindingCode{
	api.FindingCodeUnreadablePlan,
	api.FindingCodeBadRow,
	api.FindingCodeUnreadableBlock,
	api.FindingCodeBlockOutsideStep,
	api.FindingCodeUnknownMark,
	api.FindingCodeSkipMissing,
	api.FindingCodeAfterLandingOrder,
	api.FindingCodeOpenInClosedStep,
}

// readyBlockers are the findings that make the contract, the gates, the
// dependencies or the todo counts unreliable (STA-9). open-in-closed-step is
// not one: the todo it reports is counted.
var readyBlockers = []api.FindingCode{
	api.FindingCodeUnreadablePlan,
	api.FindingCodeBadRow,
	api.FindingCodeUnreadableBlock,
	api.FindingCodeBlockOutsideStep,
	api.FindingCodeUnknownMark,
	api.FindingCodeSkipMissing,
	api.FindingCodeAfterLandingOrder,
	api.FindingCodeDuplicatePlanID,
	api.FindingCodeDependencyUnknown,
	api.FindingCodeDependencySelf,
	api.FindingCodeDependencyCycle,
}

// hidingSteps are those of unreliableSteps with which a plan is not finished,
// because a step or a todo may be missing from the counts or is visibly open. A
// block that cannot be read is one of them, since a fence that is closed too
// late takes in the todos above its closing line. An open todo in a closed step
// is often one of a step whose heading was mistyped.
var hidingSteps = []api.FindingCode{
	api.FindingCodeUnreadableBlock,
	api.FindingCodeBlockOutsideStep,
	api.FindingCodeUnknownMark,
	api.FindingCodeOpenInClosedStep,
}

// judge takes back that a plan is ready to land, and that it is finished, when
// its own findings show that its steps or todos cannot be relied on.
func (e *Entry) judge() {
	if e.Report == nil {
		return
	}
	closed := !slices.ContainsFunc(e.Report.Steps, func(s Step) bool { return s.State != StateClosed })
	for _, f := range e.Findings {
		// Steps out of after-landing order hold nothing back once all of them
		// are closed.
		if !slices.Contains(unreliableSteps, f.Code) || f.Code == api.FindingCodeAfterLandingOrder && closed {
			continue
		}
		if e.unreliable == nil || f.Line < e.unreliable.Line {
			e.unreliable = &f
		}
		if e.Work == WorkFinished && slices.Contains(hidingSteps, f.Code) {
			e.Work = WorkStarted
		}
	}
	if e.unreliable != nil {
		e.ReadyToLand = false
	}
}

// ReadyFindings returns the findings of the plan that refuse a ready mark
// (STA-9), and a run of the plan.
func (e *Entry) ReadyFindings() []plan.Finding {
	return slices.DeleteFunc(slices.Clone(e.Findings), func(f plan.Finding) bool {
		return !slices.Contains(readyBlockers, f.Code)
	})
}

func byLine(a, b plan.Finding) int { return cmp.Compare(a.Line, b.Line) }

func (e *Entry) find(code api.FindingCode, line int, format string, args ...any) {
	e.Findings = append(e.Findings, plan.Finding{Code: code, Line: line, Message: fmt.Sprintf(format, args...)})
}

// findOwn adds the findings that the plan shows without the others.
func (e *Entry) findOwn() {
	p := e.Plan
	e.Findings = slices.Clone(p.Findings)
	for _, problem := range p.Errors {
		e.find(cmp.Or(problem.Code, api.FindingCodeUnreadablePlan), problem.Line, "%s", problem.Message)
	}
	for _, problem := range p.AboveSteps {
		e.find(api.FindingCodeBlockOutsideStep, problem.Line, "%s", problem.Message)
	}
	for _, step := range p.Steps() {
		for _, problem := range step.Errors {
			e.find(api.FindingCodeUnreadableBlock, problem.Line, "%s", problem.Message)
		}
	}
	if e.Report != nil {
		e.findInSteps()
	}
}

// findInSteps adds what the statuses of the steps show.
func (e *Entry) findInSteps() {
	p, report := e.Plan, e.Report
	skipped := map[string]struct{}{}
	for _, row := range p.Rows {
		if row.Event == plan.EventSkip {
			skipped[row.Todo] = struct{}{}
		}
	}
	for _, section := range p.Steps() {
		for _, todo := range section.Todos {
			if _, recorded := skipped[todo.ID]; todo.State == plan.StateSkipped && !recorded {
				e.find(api.FindingCodeSkipMissing, todo.Line, "the todo %q is skipped and has no skip row", todo.Text)
			}
		}
	}

	landing := false
	for _, step := range report.Steps {
		if landing && step.unknown == nil && !step.AfterLanding {
			e.find(
				api.FindingCodeAfterLandingOrder,
				step.Line,
				"the step %q follows an after_landing step, so it needs after_landing too",
				step.Title,
			)
		}
		landing = landing || step.AfterLanding
		for _, todo := range step.OpenTodos {
			e.find(api.FindingCodeOpenInClosedStep, todo.Line, "the todo %q is open in a closed step", todo.Text)
		}
		for _, unbacked := range step.Unbacked {
			e.find(
				api.FindingCodeCloseUnbacked,
				unbacked.Row.Line,
				"the %s row is not backed: %s",
				unbacked.Row.Event,
				strings.Join(unbacked.Missing, "; "),
			)
		}
	}
}

// findDuplicates reports each of the files that share a plan ID (ID-2).
func findDuplicates(entries []Entry, byID map[string][]int) {
	for i := range entries {
		e := &entries[i]
		var others []string
		for _, j := range byID[e.Plan.ScopeID()] {
			if j != i {
				others = append(others, entries[j].Path)
			}
		}
		if len(others) > 0 {
			e.find(
				api.FindingCodeDuplicatePlanID,
				0,
				"%s has the plan ID %s too; in the copy, delete the plan key "+
					"and the Record section, set every checkbox to [ ] and run ratchet plan init on it",
				strings.Join(others, ", "),
				e.Plan.ScopeID(),
			)
		}
	}
}

// findBadDependencies reports the entries of depends_on that ORD-12 refuses, at
// their lines.
func findBadDependencies(entries []Entry, byID map[string][]int) {
	// one returns the only entry with the ID, or nil.
	one := func(id string) *Entry {
		if len(byID[id]) != 1 {
			return nil
		}
		return &entries[byID[id][0]]
	}
	cyclic := canCycle(entries, one)
	// inCycle is one, for the plans that can be in a cycle.
	inCycle := func(id string) *Entry {
		if _, found := cyclic[id]; !found {
			return nil
		}
		return one(id)
	}
	for i := range entries {
		e := &entries[i]
		lines := map[string]int{}
		for _, entry := range e.Plan.DependsOn {
			first, repeated := lines[entry.ID]
			switch {
			case repeated:
				e.find(
					api.FindingCodeDependencyRepeated,
					entry.Line,
					"depends_on lists %q at line %d too",
					entry.ID,
					first,
				)
				continue
			case entry.ID == e.Plan.ScopeID():
				e.find(api.FindingCodeDependencySelf, entry.Line, "depends_on names the plan itself")
			// An entry that is not a plan ID is an error at its line already.
			case len(byID[entry.ID]) == 0 && plan.IsID(entry.ID):
				e.find(
					api.FindingCodeDependencyUnknown,
					entry.Line,
					"depends_on names %q, which matches no plan",
					entry.ID,
				)
			case inCycle(entry.ID) != nil && inCycle(e.Plan.ID) != nil:
				if path := pathBetween(inCycle, entry.ID, e.Plan.ID); path != nil {
					e.find(
						api.FindingCodeDependencyCycle,
						entry.Line,
						"a cycle of dependencies: %s",
						cycleText(one, append([]string{e.Plan.ID}, path...)),
					)
				}
			}
			lines[entry.ID] = entry.Line
		}
	}
}

// canCycle returns the IDs that a cycle can run through: those left when the
// plans with no dependency among the rest are dropped until none is left.
// Without it, a search for each entry of a large set with no cycle costs
// seconds. A plan whose ID two files have, or that has none, is never one.
func canCycle(entries []Entry, one func(string) *Entry) map[string]struct{} {
	left := map[string]struct{}{}
	for _, e := range entries {
		if one(e.Plan.ID) != nil {
			left[e.Plan.ID] = struct{}{}
		}
	}
	// count holds how many entries of each plan name one that is left, and
	// dependents the plans that name each.
	count, dependents := map[string]int{}, map[string][]string{}
	for id := range left {
		for _, d := range one(id).Plan.DependsOn {
			if _, found := left[d.ID]; found {
				count[id]++
				dependents[d.ID] = append(dependents[d.ID], id)
			}
		}
	}
	var drop []string
	for id := range left {
		if count[id] == 0 {
			drop = append(drop, id)
		}
	}
	for ; len(drop) > 0; drop = drop[1:] {
		delete(left, drop[0])
		for _, id := range dependents[drop[0]] {
			if count[id]--; count[id] == 0 {
				drop = append(drop, id)
			}
		}
	}
	return left
}

// pathBetween returns a shortest chain of dependencies from one plan to
// another, both included, or nil. Of two as short, the one through the earlier
// entry is returned. A search for each entry gives every plan of a cycle a
// finding at its own line, and two cycles that share a plan one each, without
// listing every cycle, of which there can be very many.
func pathBetween(one func(string) *Entry, from, to string) []string {
	// before holds the plan that each one was reached from.
	before := map[string]string{from: ""}
	for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		if at == to {
			var path []string
			for id := to; id != ""; id = before[id] {
				path = append(path, id)
			}
			slices.Reverse(path)
			return path
		}
		for _, next := range one(at).Plan.DependsOn {
			if _, seen := before[next.ID]; !seen && one(next.ID) != nil {
				before[next.ID] = at
				queue = append(queue, next.ID)
			}
		}
	}
	return nil
}

// cycleText names the plans in the order that depends_on leads through them.
func cycleText(one func(string) *Entry, ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = fmt.Sprintf("%q (%s)", one(id).Plan.Title, id)
	}
	return strings.Join(names, " depends on ")
}

// findNearGroups reports the group of a single plan that is within two edits of
// another group, which is likely a mistyped name (ORD-16).
func findNearGroups(entries []Entry) {
	count := map[string]int{}
	for _, e := range entries {
		if e.Plan.Group != "" {
			count[e.Plan.Group]++
		}
	}
	for i := range entries {
		e := &entries[i]
		group := e.Plan.Group
		if count[group] != 1 {
			continue
		}
		var others, folded []string
		for other := range count {
			if other != group {
				others = append(others, other)
			}
		}
		slices.Sort(others)
		for _, other := range others {
			folded = append(folded, markdown.Fold(other))
		}
		if near, found := markdown.NearMiss(markdown.Fold(group), folded); found {
			e.find(
				api.FindingCodeGroupNearMatch,
				e.Plan.GroupLine,
				"the group %q is used by this plan alone and is close to %q",
				group,
				others[slices.Index(folded, near)],
			)
		}
	}
}
