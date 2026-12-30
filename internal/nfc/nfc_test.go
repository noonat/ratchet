package nfc_test

import (
	"testing"

	"github.com/noonat/ratchet/internal/nfc"
)

func TestString(t *testing.T) {
	t.Parallel()

	// An e and a combining acute accent are one character.
	if got := nfc.String("cafe\u0301"); got != "caf\u00e9" {
		t.Errorf("String = %q", got)
	}
}
