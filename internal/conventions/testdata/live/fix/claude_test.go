//go:build live

package fix

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestLiveClaude(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-1/2")
}
