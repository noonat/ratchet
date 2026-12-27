//go:build !live

package testutil_test

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// TestLiveCommandNeedsTheLiveTag takes what it expects of this binary from the
// same constant, so it cannot see a wrong one.
func TestABuildWithoutTheLiveTagIsNotLive(t *testing.T) {
	t.Parallel()

	if testutil.LiveBuild {
		t.Error("liveBuild is true without the live tag, so LiveCommand would run the real program in make check")
	}
}
