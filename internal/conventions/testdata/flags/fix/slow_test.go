package fix

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestSlow(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	t.Error("the slow test ran")
}
