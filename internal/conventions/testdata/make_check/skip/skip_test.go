package fix

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestClaim(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-3/1")
	t.Skip("the fixture's skip")
}
