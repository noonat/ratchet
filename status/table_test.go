package status_test

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode"

	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// The blanks, some of which only Markdown's parser and not Unicode, or only
// Unicode and not the parser, takes for one.
var tableBlanks = []string{" ", "  ", "\t", "\v", "\f", "\u00a0", "\u2003", "\u3000"}

// randomTable is a plan with a table of rows that hold more, fewer and as many
// cells as its header, at the top level, in a list item or in a quote.
func randomTable(r *rand.Rand) string {
	pick := func(of []string) string { return of[r.IntN(len(of))] }
	word := func() string {
		return pick([]string{"a", "bb", "c d", "`e | f`", "g\\|h", "*i*", "`j\\|k`", "\\", "|", ""})
	}
	cell := func() string {
		out := word()
		for r.IntN(3) == 0 {
			out = pick(tableBlanks) + out
		}
		for r.IntN(3) == 0 {
			out += pick(tableBlanks)
		}
		if r.IntN(4) == 0 {
			out += word()
		}
		return out
	}
	row := func(cells int) string {
		parts := make([]string, cells)
		for i := range parts {
			parts[i] = cell()
		}
		out := strings.Join(parts, "|")
		if r.IntN(3) > 0 {
			out = "|" + out
		}
		if r.IntN(3) > 0 {
			out += "|"
		}
		// Blanks outside the outer pipes are what a second count of the cells
		// got wrong.
		if r.IntN(3) == 0 {
			out = pick(tableBlanks) + out
		}
		if r.IntN(3) == 0 {
			out += pick(tableBlanks)
		}
		return out
	}

	columns := 1 + r.IntN(3)
	lines := []string{"|" + strings.Repeat(" h |", columns), "|" + strings.Repeat("---|", columns)}
	for range 1 + r.IntN(3) {
		lines = append(lines, row(1+r.IntN(columns+3)))
	}
	firstPrefix, restPrefix := "", ""
	switch r.IntN(4) {
	case 1:
		firstPrefix, restPrefix = "- ", "  "
	case 2:
		firstPrefix, restPrefix = "> ", "> "
	case 3:
		firstPrefix, restPrefix = "> - ", ">   "
	}
	return tablePrefix + firstPrefix + strings.Join(lines, "\n"+restPrefix) + "\n"
}

const tablePrefix = frontPrefix + "## Step\n\n- [ ] a\n\n"

// checkTableHashes changes one letter of a random table to one that it does not
// have, and requires another text hash.
func checkTableHashes(t *testing.T, seed uint64) {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, 0))
	doc := randomTable(r)
	table := doc[len(tablePrefix):]
	var letters []int
	for i, c := range table {
		if unicode.IsLetter(c) {
			letters = append(letters, len(tablePrefix)+i)
		}
	}
	at := letters[r.IntN(len(letters))]
	changed := doc[:at] + "z" + doc[at+1:]

	before, err := status.Hash(plan.Parse([]byte(doc)))
	if err != nil {
		t.Fatalf("seed %d: %v in %q", seed, err, table)
	}
	after, err := status.Hash(plan.Parse([]byte(changed)))
	if err != nil {
		t.Fatalf("seed %d: %v in %q", seed, err, changed[len(tablePrefix):])
	}
	if before.Text == after.Text {
		t.Errorf("seed %d: the change of byte %d keeps the text hash of %q", seed, at-len(tablePrefix), table)
	}
}

func TestEveryLetterOfATableIsInTheTextHash(t *testing.T) {
	t.Parallel()

	for seed := range uint64(150) {
		checkTableHashes(t, seed)
		if t.Failed() {
			return
		}
	}
}

// FuzzEveryLetterOfATableIsInTheTextHash tries more tables than the test above:
//
//	go test ./status -run '^$' -fuzz FuzzEveryLetterOfATable -fuzztime 200000x
//
// Not parallel: testing.F has no Parallel.
func FuzzEveryLetterOfATableIsInTheTextHash(f *testing.F) {
	f.Add(uint64(0))
	f.Fuzz(checkTableHashes)
}
