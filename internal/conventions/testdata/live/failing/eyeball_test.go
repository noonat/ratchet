//go:build live

package failing

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestLiveEyeball(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-3/3")
	t.Error("the live failure")
}
