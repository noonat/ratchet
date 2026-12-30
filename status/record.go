package status

import (
	"fmt"
	"maps"
	"slices"

	"github.com/noonat/ratchet/plan"
)

// The functions here read rows in the order of the file, which is the order
// they were written in. Only Reusable compares the time of one row with that of
// another, to refuse a pass (GATE-7).

// passed reports a gate row that records a pass (STA-2).
func passed(row plan.Row) bool {
	return row.Exit != nil && *row.Exit == 0 &&
		len(row.Before) == len(row.After) && differs(row.After, row.Before) == ""
}

// differs returns the first repository of want, by name, whose fingerprint in
// got is missing or another one, and "" when there is none. A missing one is
// not a null one.
func differs(got, want map[string]*string) string {
	for _, repo := range slices.Sorted(maps.Keys(want)) {
		tree, found := got[repo]
		if !found || (tree == nil) != (want[repo] == nil) || tree != nil && *tree != *want[repo] {
			return repo
		}
	}
	return ""
}

// voids reports a row that ends the acks and checked rows of its step above it
// (STA-4).
func voids(row plan.Row) bool {
	return row.Event == plan.EventReopen || row.Event == plan.EventGate && !passed(row)
}

// voided returns the index of the step's latest row that voids, and -1 when it
// has none. An ack or checked row counts only after it (STA-4).
func voided(rows []plan.Row, step string) int {
	for i, row := range slices.Backward(rows) {
		if row.Step == step && voids(row) {
			return i
		}
	}
	return -1
}

// Voids counts the rows of the step that void.
func Voids(rows []plan.Row, step string) int {
	n := 0
	for _, row := range rows {
		if row.Step == step && voids(row) {
			n++
		}
	}
	return n
}

// given returns the step's latest ack row for the name that counts, or nil.
func given(rows []plan.Row, step, name string) *plan.Row {
	after := voided(rows, step)
	for i, row := range slices.Backward(rows) {
		if i > after && row.Event == plan.EventAck && row.Step == step && row.Ack == name {
			return &rows[i]
		}
	}
	return nil
}

// missing returns what the close or checked row at index i lacks to be backed,
// and nothing when it is backed (STA-14). Only the rows above it are read, so
// a later failure or reopen does not change the answer.
func missing(rows []plan.Row, i int) []string {
	row, above := rows[i], rows[:i]
	var parts []string
	for _, relied := range row.Relied {
		if part := unproven(above, row.Trees, relied); part != "" {
			parts = append(parts, part)
		}
	}
	// A checked row has no acks.
	for _, name := range row.Acks {
		if given(above, row.Step, name) == nil {
			parts = append(parts, fmt.Sprintf("no ack row for %q that counts is above it", name))
		}
	}
	return parts
}

// unproven returns why no row proves a relied entry, and "" when one does.
func unproven(above []plan.Row, trees map[string]*string, relied plan.Relied) string {
	command := fmt.Sprintf("%q in %s, directory %s", relied.Run, relied.Repo, relied.Dir)
	// Without it, the comparison of fingerprints below would pass without
	// comparing those of the command's own repository.
	if _, found := trees[relied.Repo]; !found {
		return fmt.Sprintf(`"trees" has no fingerprint of %s for %s`, relied.Repo, command)
	}
	why := fmt.Sprintf("no gate row above it records %s for step %s at the time it gives", command, relied.Step)
	// Times are to the second, so more than one row can match.
	for _, row := range above {
		if row.Event != plan.EventGate || row.Step != relied.Step || row.Run != relied.Run ||
			row.Repo != relied.Repo || row.Dir != relied.Dir || !row.At.Equal(relied.At) {
			continue
		}
		if !passed(row) {
			why = fmt.Sprintf("the gate row at line %d records a failure of %s", row.Line, command)
		} else if repo := differs(row.After, trees); repo != "" {
			why = fmt.Sprintf(
				`the gate row at line %d passed %s on other files of %s than "trees" gives`,
				row.Line,
				command,
				repo,
			)
		} else {
			return ""
		}
	}
	return why
}
