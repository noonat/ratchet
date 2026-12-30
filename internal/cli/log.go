package cli

import (
	"strconv"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
)

// logPage is the record as text, one line for each row (STA-11).
func logPage(l *engine.Log) page {
	var p page
	for _, row := range l.Rows {
		by := "by " + row.By
		if row.Via != "" {
			by += " via " + row.Via
		}
		p.row("log", "", cell{text: row.At, style: styleDim}, cell{text: row.Event, style: styleBold}, plain(by), plain(row.StepTitle),
			plain(rowText(row)))
	}
	return p
}

// rowText says what a row holds beside who, when and which step.
func rowText(row api.Row) string {
	switch {
	case row.Event == "gate":
		end := "exited " + string(row.Exit)
		if row.Ended != "" {
			end = row.Ended
		}
		return row.Run + " in " + row.Repo + ", " + row.Dir + " " + end
	case row.Ack != "":
		return row.Ack + " (" + row.Channel + ")"
	case row.Todo != "" && row.Reason != "":
		return row.Todo + " " + row.Text + ": " + row.Reason
	case row.Todo != "":
		return row.Todo
	case len(row.Acks) > 0:
		return "with " + strconv.Itoa(len(row.Acks)) + " acks: " + strings.Join(row.Acks, ", ")
	}
	return row.Reason + row.Note
}

// checkPage is one line for each finding, which editors and terminals make a
// link of (AGC-22).
func checkPage(c *engine.Check) page {
	var p page
	for _, f := range c.Findings.Findings {
		at := f.Path
		if f.Line > 0 {
			at += ":" + strconv.Itoa(f.Line)
		}
		p.add("", plain(at+": "+string(f.Code)+": "+f.Message))
	}
	return p
}
