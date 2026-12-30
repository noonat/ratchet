package status

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// Hashes are the two hashes that a ready row holds (STA-9).
type Hashes struct {
	// Contract covers the front matter and step declarations that a run relies on.
	Contract string
	// Text covers the approved Markdown body.
	Text string
}

// hashVersionPrefix starts each hash, and changes when a canonical form does.
const hashVersionPrefix = "h1-"

// Hash computes a plan's two hashes.
func Hash(p *plan.Plan) (Hashes, error) {
	contract, text, err := forms(p)
	if err != nil {
		return Hashes{}, err
	}
	sum := func(form []byte) string {
		digest := sha256.Sum256(form)
		return hashVersionPrefix + hex.EncodeToString(digest[:])
	}
	return Hashes{Contract: sum(contract), Text: sum(text)}, nil
}

// forms returns the canonical JSON of the contract and of the text.
func forms(p *plan.Plan) (contract, text []byte, err error) {
	switch {
	case !p.IsPlan:
		return nil, nil, errNotAPlan
	case len(p.Errors) > 0:
		return nil, nil, &Unreadable{Problems: p.Errors}
	}
	hashed, err := p.Hashed()
	if err != nil {
		return nil, nil, err
	}
	contract, err = canonical(contractForm(hashed))
	if err != nil {
		return nil, nil, errors.WithMessage(err, "the plan's contract")
	}
	text, err = canonical(textForm(hashed))
	if err != nil {
		return nil, nil, errors.WithMessage(err, "the plan's text")
	}
	return contract, text, nil
}

func contractForm(h *plan.Hashed) map[string]any {
	steps := []any{}
	for _, blocks := range h.Steps {
		// A block above the first step leaves every step's gate unknown, so it
		// is part of every step's entry. Without that, adding one to a ready
		// plan would leave the contract as it was.
		all := slices.Concat(h.Above, blocks)
		var value any
		switch {
		case slices.ContainsFunc(all, func(b plan.StepBlock) bool { return b.Unreadable }):
			var lines strings.Builder
			for _, block := range all {
				lines.WriteString(block.Lines())
			}
			value = unreadable(lines.String())
		// A step with no error has one block at most.
		case len(all) > 0:
			value = all[0].Value
		}
		steps = append(steps, value)
	}
	return map[string]any{"front": h.Front, "steps": steps}
}

// unreadable is what stands for a block with an error.
func unreadable(lines string) map[string]any {
	return map[string]any{"unreadable": lines}
}
