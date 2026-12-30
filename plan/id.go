package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/noonat/ratchet/internal/nfc"
)

// idDigits is how much of the hash an ID keeps (ID-3).
const idDigits = 6

// itemID hashes the plan's ID and the texts in NFC, with a zero byte before
// each text (ID-3). A title and a todo's text have their whitespace collapsed
// where they are read.
func itemID(prefix, planID string, texts ...string) string {
	parts := []string{planID}
	for _, text := range texts {
		parts = append(parts, nfc.String(text))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + hex.EncodeToString(sum[:])[:idDigits]
}

// identify gives each step and todo its ID. Two items with one ID cannot be
// told apart, so they make the plan unreadable (ID-7). Without a plan ID there
// is nothing to hash with, and the plan is unreadable already.
func (p *Plan) identify() {
	if p.ID == "" {
		return
	}
	lines := map[string]int{}
	unique := func(id string, line int) {
		if first, found := lines[id]; found {
			p.unreadable(line, fmt.Sprintf("the items at lines %d and %d both have the ID %s; change the text of one", first, line, id))
			return
		}
		lines[id] = line
	}
	for i := range p.Sections {
		s := &p.Sections[i]
		if s.Kind != SectionKindStep {
			continue
		}
		s.ID = itemID("s-", p.ID, s.Title)
		unique(s.ID, s.Line)
		for j := range s.Todos {
			todo := &s.Todos[j]
			todo.ID = itemID("t-", p.ID, s.Title, todo.Text)
			unique(todo.ID, todo.Line)
		}
	}
}
