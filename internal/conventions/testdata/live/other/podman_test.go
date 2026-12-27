//go:build live

package other

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestLivePodman(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-3/1")
}
