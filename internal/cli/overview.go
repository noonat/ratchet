package cli

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/status"
)

// overviewPage is the overview as text (STA-10, AGC-12).
func overviewPage(o *engine.Overview) page {
	var p page
	header := []string{strconv.Itoa(o.Open) + " open"}
	var hidden []string
	if n := o.Hidden.Finished; n > 0 {
		hidden = append(hidden, strconv.Itoa(n)+" finished")
	}
	if n := o.Hidden.Parked; n > 0 {
		hidden = append(hidden, strconv.Itoa(n)+" parked")
	}
	if len(hidden) > 0 {
		header = append(header, strings.Join(hidden, " and ")+" not shown (--all shows them)")
	}
	if n := o.Hidden.Filtered; n > 0 {
		header = append(header, strconv.Itoa(n)+" not matching the filter not shown (leave out --group and --priority)")
	}
	p.add("", plain(strings.Join(header, ", ")))

	p.blank()
	// The todos of a plan that cannot be read are not known.
	unsearched := ""
	switch n := unreadable(o.Plans); {
	case n == 1:
		unsearched = " (1 plan that cannot be read was not searched)"
	case n > 1:
		unsearched = " (" + strconv.Itoa(n) + " plans that cannot be read were not searched)"
	}
	if len(o.InProgress) == 0 {
		p.add("", plain("in progress: none"+unsearched))
	} else {
		p.add("", cell{text: "in progress" + unsearched, style: styleBold})
	}
	for i, todo := range o.InProgress {
		lines := o.Lines[i]
		p.row("progress", "  ", plain(todo.Plan), plain(todo.StepTitle), cell{text: todo.Todo, style: styleDim}, plain(first(lines)))
		for _, more := range rest(lines) {
			p.add("      ", plain(more))
		}
	}

	if len(o.Plans) == 0 && o.Open == 0 && o.Hidden == (api.Hidden{}) {
		p.blank()
		p.add("", plain("no plans in the scope; make a file a plan with: ratchet plan init <path>"+o.Flags))
	}

	grouped := slices.ContainsFunc(o.Shown, func(s engine.Shown) bool { return s.Group != "" })
	if len(o.Plans) > 0 {
		p.blank()
	}
	group := ""
	for i, plan := range o.Plans {
		if name := o.Shown[i].Group; grouped && (i == 0 || name != group) {
			group = name
			p.add("", cell{text: heading(name), style: styleBold})
		}
		if plan.Error != nil {
			p.add("  ", plain(plan.Path), cell{text: "cannot be read: " + atLine(plan.Error.Line, plan.Error.Message), style: styleRed})
			continue
		}
		priority := plan.Priority
		if priority == "" {
			priority = "--"
		}
		p.row("plans", "  ", plain(priority), plain(plan.Path), plain(plan.Title), word(o.Shown[i].Word),
			plain(counts(plan.StepCounts.Closed, plan.StepCounts.Total)),
			cell{text: flagsText(plan.PlanFacts, o.Shown[i].Flags), style: styleYellow})
		addWarnings(&p, "      ", plan.Warnings)
	}
	return p
}

// heading is a group's name on a line of its own. One that begins with what
// does not show would read as a plan's line, so it is quoted.
func heading(group string) string {
	if group == "" {
		return "(no group)"
	}
	if r, _ := utf8.DecodeRuneInString(group); unicode.IsSpace(r) || !unicode.IsGraphic(r) {
		return `"` + group + `"`
	}
	return group
}

func unreadable(plans []api.PlanSummary) int {
	n := 0
	for _, plan := range plans {
		if plan.Error != nil {
			n++
		}
	}
	return n
}

func first(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}

func rest(lines []string) []string { return lines[min(1, len(lines)):] }

func counts(closed, total int) string { return strconv.Itoa(closed) + "/" + strconv.Itoa(total) }

// atLine puts the line before a message about a file that the line names.
func atLine(n int, message string) string {
	if n == 0 {
		return message
	}
	return "line " + strconv.Itoa(n) + ": " + message
}

func addWarnings(p *page, indent string, warnings []api.Warning) {
	for _, w := range warnings {
		p.add(indent, cell{text: "warning: " + atLine(w.Line, w.Message), style: styleYellow})
	}
}

func word(w status.Word) cell {
	styles := map[status.Word]style{
		status.WordWorking: styleYellow, status.WordReady: styleGreen,
		status.WordFinished: styleDim, status.WordParked: styleDim,
	}
	return cell{text: w.String(), style: styles[w]}
}

// flagsText is STA-6's flags of a plan.
func flagsText(plan *api.PlanFacts, flags []status.Flag) string {
	texts := make([]string, len(flags))
	for i, f := range flags {
		text := f.Kind.String()
		switch {
		case f.Kind == status.FlagKindWaitingOn:
			var on []string
			for _, d := range plan.WaitingOn {
				on = append(on, waitingOn(d))
			}
			text += " " + strings.Join(on, ", ")
		case f.Count > 0:
			text = strconv.Itoa(f.Count) + " " + text
		}
		texts[i] = text
	}
	return strings.Join(texts, ", ")
}

// waitingOn names a dependency that is not met in the flag for waiting.
func waitingOn(d api.Dependency) string {
	switch {
	case d.Title == nil:
		return d.Entry + " (" + d.Reason + ")"
	case d.ParkedReason != "":
		return *d.Title + " (parked: " + d.ParkedReason + ")"
	case d.Reason != "":
		return *d.Title + " (" + d.Reason + ")"
	}
	return *d.Title + " (" + counts(*d.Closed, *d.BeforeLanding) + ")"
}
