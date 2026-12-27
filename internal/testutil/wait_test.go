package testutil_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestWaitReturnsAsSoonAsTheConditionHolds(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-11/1")

	calls := 0
	testutil.Wait(t, func() (string, bool) {
		calls++
		return "", calls == 3
	})
	if calls != 3 {
		t.Errorf("check ran %d times, want 3", calls)
	}
	if testutil.WaitLimit != 30*time.Second {
		t.Errorf("Wait allows %s, want 30s", testutil.WaitLimit)
	}
}

// recorder keeps a failure instead of failing the test.
type recorder struct {
	testing.TB
	failure string
}

func (r *recorder) Helper() {}

func (r *recorder) Fatal(args ...any) { r.failure = fmt.Sprint(args...) }

func TestWaitThatTimesOutPrintsWhatItSawLast(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-11/1")

	r := &recorder{TB: t}
	calls := 0
	start := time.Now()
	testutil.WaitWithin(r, 100*time.Millisecond, func() (string, bool) {
		calls++
		return fmt.Sprintf("line %d", calls), false
	})
	// Far above the limit given, and below the one Wait uses.
	if took := time.Since(start); took >= testutil.WaitLimit {
		t.Errorf("a wait of 100ms took %s", took)
	}
	if want := fmt.Sprintf("last saw: line %d\n", calls); calls < 2 || !strings.Contains(r.failure, want) {
		t.Errorf("after %d calls the failure was %q, want it to hold %q", calls, r.failure, want)
	}
}
