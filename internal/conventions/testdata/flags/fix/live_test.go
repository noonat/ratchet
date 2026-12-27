//go:build live

package fix

import "testing"

func TestLiveClaude(t *testing.T) {
	t.Parallel()
	t.Error("the live test ran")
}
