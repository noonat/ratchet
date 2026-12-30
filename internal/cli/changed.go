package cli

import (
	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// changedView is what a command that changes plans prints. Standard output has
// a line for each item that the command succeeded on, so it is empty when
// nothing was done, and standard error has each refusal.
func changedView(c *engine.Changed, json bool) view {
	v := view{document: c.Results, warnings: c.Notices}
	for i, r := range c.Results.Results {
		if r.Error != nil {
			v.failed = true
			if !json {
				v.failures = append(v.failures, r.Error)
			}
			continue
		}
		unchanged := c.Unchanged != nil && c.Unchanged[i]
		if c.Appended != "" {
			v.text = append(v.text, appendedPage(r, c.Appended, unchanged)...)
			continue
		}
		v.text = append(v.text, resultPage(r, unchanged)...)
	}
	return v
}

func resultPage(r api.Result, unchanged bool) page {
	var p page
	switch r.Kind {
	case api.ItemKindPlan:
		cells := []cell{plain(r.Plan), plain("is plan"), {text: r.PlanID, style: styleBold}}
		if r.After != nil {
			cells = append(cells, plain("("+r.After.Approval+", "+r.After.Work+")"))
		}
		p.add("", cells...)
	case api.ItemKindTodo, api.ItemKindStep:
		before, after := stateWord(r.Before), stateWord(r.After)
		change := before + " -> " + after
		switch {
		case unchanged:
			change = "already " + after + ", nothing changed"
		// Only a skip writes without changing the state.
		case before == after && r.Kind == api.ItemKindTodo:
			change = "already " + after + ", the new reason is recorded"
		}
		p.add("", cell{text: r.ID, style: styleBold}, plain(change), plain(r.Plan))
	}
	for _, note := range r.Notes {
		p.add("  ", cell{text: "note: " + note, style: styleYellow})
	}
	return p
}

// appendedWords say what an event of plan append did, and unchangedWords why
// one that wrote nothing had nothing to do.
var (
	appendedWords = map[plan.Event]string{
		plan.EventReady:   "marked ready",
		plan.EventUnready: "marked unready",
		plan.EventPark:    "parked",
		plan.EventUnpark:  "unparked",
		plan.EventBlock:   "blocked",
		plan.EventUnblock: "unblocked",
		plan.EventReopen:  "reopened",
		plan.EventAck:     "acked",
	}
	unchangedWords = map[plan.Event]string{
		plan.EventUnpark:  "not parked, nothing changed",
		plan.EventUnblock: "not blocked, nothing changed",
		plan.EventAck:     "already acked, nothing changed",
	}
)

// appendedPage is the line of a row that was appended: what it did, and the
// status of the plan or the step after it.
func appendedPage(r api.Result, event plan.Event, unchanged bool) page {
	var p page
	did := appendedWords[event]
	if unchanged {
		did = unchangedWords[event]
	}
	cells := []cell{{text: r.ID, style: styleBold}, plain(did)}
	switch {
	case r.Kind == api.ItemKindStep:
		change := stateWord(r.After)
		if before := stateWord(r.Before); before != change {
			change = before + " -> " + change
		}
		cells = append(cells, plain("("+change+")"), plain(r.Plan))
	case r.After != nil:
		cells = append(cells, plain("("+r.After.Approval+", "+r.After.Work+")"))
	}
	p.add("", cells...)
	for _, note := range r.Notes {
		p.add("  ", cell{text: "note: " + note, style: styleYellow})
	}
	return p
}

func stateWord(s *api.ItemState) string {
	switch {
	case s == nil:
		return ""
	case s.Status != "":
		return s.Status
	}
	return s.State
}

func shownChange(e engine.Engine, q scope.Request, c *engine.Changed, json, started bool) view {
	v := changedView(c, json)
	if !json {
		addChangeHints(&v.text, e, q, c.Results.Results, hintContext{started: started})
	}
	return v
}
