package fix

import (
	"os"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestClaim(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-1/2")
	if err := os.WriteFile("written.txt", nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
