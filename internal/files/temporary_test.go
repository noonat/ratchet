package files_test

import (
	"testing"

	"github.com/noonat/ratchet/internal/files"
)

func TestIsTemporary(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		".plan.md.ratchet-HHHHHHHHHHHHHHHHHHHHHHHHHH.tmp": true,
		"..hidden.ratchet-IIIIIIIIIIIIIIIIIIIIIIIIII.tmp": true,
		"plan.md.ratchet-HHHHHHHHHHHHHHHHHHHHHHHHHH.tmp":  false,
		".plan.md.ratchet-123":                            false,
		".plan.md.ratchet.tmp":                            false,
		".ratchet-HHHHHHHHHHHHHHHHHHHHHHHHHH.tmp":         false,
		".plan.md": false,
		// A user's own file, and random parts that Ratchet does not make.
		".notes.ratchet-ideas.tmp":                         false,
		".plan.md.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAA.tmp":   false,
		".plan.md.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAAA.tmp": false,
		".plan.md.ratchet-aaaaaaaaaaaaaaaaaaaaaaaaaa.tmp":  false,
		".plan.md.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAA1.tmp":  false,
	} {
		if got := files.IsTemporary(name); got != want {
			t.Errorf("IsTemporary(%q) = %v", name, got)
		}
	}
}
