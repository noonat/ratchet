package fix

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestClaim(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-7/99")
}
