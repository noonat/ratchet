package broken

import "testing"

func TestBroken(t *testing.T) {
	t.Parallel()
	t.Error("the fixture's failure")
}
