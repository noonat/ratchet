package status

import (
	"maps"
	"slices"
	"time"

	"github.com/noonat/ratchet/plan"
)

// Reusable returns the gate row whose recorded pass of the command stands in for
// a run of it, and false when the command has to run (GATE-7). trees holds the
// current fingerprint of each repository that the command's gate runs in, and
// nil for one that could not be taken. The rows can be of any step.
//
// A row is not proof of who ran the command. Anything that can write the plan
// can write one that this returns.
func Reusable(rows []plan.Row, c Command, trees map[string]*string) (plan.Row, bool) {
	// Two null fingerprints are one value in a row (STA-2), and say nothing
	// about the files.
	if len(trees) == 0 || slices.Contains(slices.Collect(maps.Values(trees)), nil) {
		return plan.Row{}, false
	}
	ofCommand := func(row plan.Row) bool {
		return row.Event == plan.EventGate && row.Run == c.Run && row.Repo == c.Repo && row.Dir == c.Dir
	}
	// The latest end of a failure, by the rows' own times. A failure that
	// another gate recorded while a run was under way is above that run's row,
	// so the place of the two does not say which came first.
	var failed *time.Time
	for _, row := range rows {
		if ofCommand(row) && !passed(row) && (failed == nil || row.At.After(*failed)) {
			failed = &row.At
		}
	}
	for _, row := range slices.Backward(rows) {
		if !ofCommand(row) {
			continue
		}
		// A failure voids every pass above it, whatever its files were.
		if !passed(row) {
			break
		}
		// An older pass can match where a later one does not, as when two steps
		// that share the command run their gates in other repositories.
		// A pass has one set of fingerprints before and after, so one of the two
		// maps is compared.
		if (failed == nil || startedAfter(row, *failed)) && differs(row.After, trees) == "" {
			return row, true
		}
	}
	return plan.Row{}, false
}

// startedAfter reports a gate row whose run started in a later second than the
// one of end. The run started "ms" before "at", and "at" is to the second, so
// one that started in the same second counts as not after.
func startedAfter(row plan.Row, end time.Time) bool {
	// "ms" can be any number that is not negative, and as a time.Duration a
	// large one overflows and gives a start that is later than "at".
	return row.Millis <= row.At.UnixMilli()-(end.Unix()+1)*1000
}

// Differing returns, in order, the repositories of want whose fingerprint in got
// is missing or another one.
func Differing(got, want map[string]*string) []string {
	var repos []string
	for _, repo := range slices.Sorted(maps.Keys(want)) {
		if differs(got, map[string]*string{repo: want[repo]}) != "" {
			repos = append(repos, repo)
		}
	}
	return repos
}
