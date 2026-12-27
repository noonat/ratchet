package fix

import (
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestUnmarked(t *testing.T) {
	t.Parallel()
	time.Sleep(2 * time.Second)
}

func TestMarked(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	time.Sleep(2 * time.Second)
}
