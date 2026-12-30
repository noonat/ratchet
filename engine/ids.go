package engine

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// item is one step or todo that a command was given.
type item struct {
	// given is the ID as the caller wrote it, and id the part of it that names
	// the item.
	given string
	id    string
	kind  api.ItemKind
	// plan is the index of its plan in the reading.
	plan int
}

const (
	stepPrefix = "s-"
	todoPrefix = "t-"
)

// IsStepID reports an ID, with or without its plan's, that is written as a
// step's.
func IsStepID(written string) bool {
	_, id, qualified := strings.Cut(written, ":")
	if !qualified {
		id = written
	}
	return strings.HasPrefix(id, stepPrefix)
}

// SplitIDs returns the IDs of the arguments, of which one can hold several,
// separated by spaces or commas (AGC-2).
func SplitIDs(args []string) []string {
	var ids []string
	for _, arg := range args {
		ids = append(ids, strings.FieldsFunc(arg, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })...)
	}
	return ids
}

// resolve finds every item before anything is written, and refuses the whole
// command when one is not an item of a plan that can be worked (AGC-2). An item
// given twice is one.
func (r *reading) resolve(command string, given []string, steps bool) ([]item, error) {
	var items []item
	for _, written := range given {
		found, err := r.lookup(command, written, steps)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(items, func(i item) bool { return i.plan == found.plan && i.id == found.id }) {
			items = append(items, found)
		}
	}
	return items, nil
}

// lookup finds one ID among the plans of the scope (ID-7).
func (r *reading) lookup(command, written string, steps bool) (item, error) {
	qualifier, id, qualified := strings.Cut(written, ":")
	if !qualified {
		qualifier, id = "", written
	}
	found := item{given: written, id: id, kind: api.ItemKindTodo}
	if strings.HasPrefix(id, stepPrefix) {
		found.kind = api.ItemKindStep
	}
	if found.kind == api.ItemKindStep && !steps {
		return item{}, &api.Refusal{
			Code: api.CodeWrongKind,
			Message: fmt.Sprintf(
				"%s takes the IDs of todos, which start with %s, and %s is the ID of a step, which starts with %s",
				command,
				todoPrefix,
				written,
				stepPrefix,
			),
			Fix: []string{r.listCommand(qualifier, found)},
		}
	}

	var matches []int
	var unsearched []string
	for i, f := range r.listing.Plans {
		p := r.entries[i].Plan
		switch {
		case !f.InScope || qualifier != "" && p.ScopeID() != qualifier:
		case has(p, found):
			matches = append(matches, i)
		case p.ID == "" && r.entries[i].Err != nil:
			// Without a plan ID, no item of it has one.
			unsearched = append(unsearched, r.listing.Name(f))
		}
	}
	switch {
	case len(matches) == 0:
		return item{}, r.unknownID(found, qualifier, unsearched)
	case len(matches) > 1 && slices.ContainsFunc(matches, func(i int) bool {
		return r.entries[i].Plan.ScopeID() != r.entries[matches[0]].Plan.ScopeID()
	}):
		return item{}, r.ambiguousID(written, found, matches)
	}
	// Two files with one plan ID are both here, and the refusal of either says
	// both (ID-2).
	found.plan = matches[0]
	if refusal := r.view(found.plan).unreadable(); refusal != nil {
		return item{}, refusal
	}
	return found, nil
}

// has reports a plan with a step or a todo of the item's ID.
func has(p *plan.Plan, i item) bool {
	return slices.ContainsFunc(p.Steps(), func(s plan.Section) bool {
		if i.kind == api.ItemKindStep {
			return s.ID == i.id && i.id != ""
		}
		return slices.ContainsFunc(s.Todos, func(t plan.Todo) bool { return t.ID == i.id && i.id != "" })
	})
}

// unknownID refuses an ID that no item has, and prints the list command for the
// scope that was used (ID-6).
func (r *reading) unknownID(missed item, qualifier string, unsearched []string) error {
	message := "no item in the scope has the ID " + missed.given +
		"; an ID changes when the text of its item is edited, so list the IDs again"
	if len(unsearched) > 0 {
		message += "; these cannot be read and were not searched: " + strings.Join(unsearched, ", ")
	}
	return &api.Refusal{Code: api.CodeUnknownID, Message: message, Fix: []string{r.listCommand(qualifier, missed)}}
}

// listCommand is the command that shows the IDs that were meant. The overview
// shows none of an item that is not in progress, so it names a plan where one
// can be told: the only one with the item, or the only one there is. With a
// plan of the scope that cannot be read, it is the overview, which says so,
// because the item may be in that one.
func (r *reading) listCommand(qualifier string, wanted item) string {
	var among, holding []string
	for i, f := range r.listing.Plans {
		p := r.entries[i].Plan
		if f.InScope && r.entries[i].Err != nil {
			return "ratchet list" + r.listing.Flags()
		}
		if !f.InScope || qualifier != "" && p.ScopeID() != qualifier {
			continue
		}
		among = append(among, r.listing.Name(f))
		if has(p, wanted) {
			holding = append(holding, r.listing.Name(f))
		}
	}
	if len(holding) == 0 {
		holding = among
	}
	command := "ratchet list"
	if len(holding) == 1 {
		command += " " + scope.Quote(holding[0])
	}
	return command + r.listing.Flags()
}

func (r *reading) ambiguousID(written string, i item, matches []int) error {
	var items []api.Item
	var named []string
	for _, m := range matches {
		qualified := r.entries[m].Plan.ScopeID() + ":" + i.id
		name := r.listing.Name(r.listing.Plans[m])
		items = append(items, api.Item{ID: qualified, Title: r.entries[m].Plan.Title, Path: name})
		named = append(named, qualified+" in "+name)
	}
	return &api.Refusal{
		Code: api.CodeAmbiguous,
		Message: fmt.Sprintf(
			"%s is in %d plans; give it with its plan's ID: %s",
			written,
			len(matches),
			strings.Join(named, ", "),
		),
		Fix:   []string{"ratchet list" + r.listing.Flags()},
		Items: items,
	}
}
