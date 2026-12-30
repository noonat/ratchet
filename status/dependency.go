package status

import (
	"fmt"
	"slices"
)

// DependencyState is whether an entry of depends_on is met (ORD-9).
type DependencyState int

const (
	// DependencyStateMet is a plan whose work before landing is done.
	DependencyStateMet DependencyState = iota + 1
	// DependencyStateWaiting is a resolved dependency whose required work remains.
	DependencyStateWaiting
	// DependencyStateParked is a plan that was set aside (STA-7).
	DependencyStateParked
	// DependencyStateUnresolved is an entry that names no one plan of the set.
	DependencyStateUnresolved
)

var dependencyNames = [...]string{DependencyStateMet: "met", DependencyStateWaiting: "waiting", DependencyStateParked: "parked", DependencyStateUnresolved: "unresolved"}

func (s DependencyState) String() string { return dependencyNames[s] }

// Dependency is an entry of depends_on and the plan it names.
type Dependency struct {
	// ID is the plan ID named by the dependency.
	ID string
	// Line is the line of the depends_on entry.
	Line int
	// State shows whether the dependency is met, waiting, parked, or unresolved.
	State DependencyState
	// Title is the heading of the plan the dependency resolves to.
	Title string
	// Path is the reported file path of the plan the dependency resolves to.
	Path string
	// Closed counts the named plan's closed steps before landing.
	Closed int
	// BeforeLanding counts all of the named plan's steps before landing.
	BeforeLanding int
	// Reason says why the dependency is not met when the counts do not: the
	// reason of a park, or what is wrong with the plan.
	Reason string
}

// meets reports a plan that meets a dependency on it. One whose first step is
// after-landing has no work before landing, so it has to be finished.
func (e *Entry) meets() bool {
	return e.ReadyToLand && e.Work != WorkParked && (e.BeforeLanding > 0 || e.Work == WorkFinished)
}

// Waiting returns the dependencies that are not met. For an entry with Err they
// are those of the entries of depends_on that could be read, so none does not
// mean that the plan waits on nothing.
func (e *Entry) Waiting() []Dependency {
	return slices.DeleteFunc(slices.Clone(e.Dependencies), func(d Dependency) bool { return d.State == DependencyStateMet })
}

func dependencies(entries []Entry, byID map[string][]int, e *Entry) []Dependency {
	var found []Dependency
	seen := map[string]struct{}{}
	for _, entry := range e.Plan.DependsOn {
		if _, repeated := seen[entry.ID]; repeated {
			continue
		}
		seen[entry.ID] = struct{}{}
		d := Dependency{ID: entry.ID, Line: entry.Line, State: DependencyStateUnresolved}
		switch files := byID[entry.ID]; {
		case len(files) > 1:
			d.Reason = "more than one file has this plan ID"
		case len(files) == 1:
			on := &entries[files[0]]
			d.Title, d.Path = on.Plan.Title, on.Path
			d.Closed, d.BeforeLanding = on.Closed, on.BeforeLanding
			d.State = DependencyStateWaiting
			switch {
			case on.Err != nil:
				d.Reason = "the plan cannot be read"
			case on == e:
				d.Reason = "a plan's dependency on itself is never met"
			case on.meets():
				d.State = DependencyStateMet
			case on.Work == WorkParked:
				d.State, d.Reason = DependencyStateParked, on.Parked.Reason
			case on.unreliable != nil:
				d.Reason = fmt.Sprintf("the plan has a finding: %s at line %d", on.unreliable.Code, on.unreliable.Line)
			}
		}
		found = append(found, d)
	}
	return found
}
