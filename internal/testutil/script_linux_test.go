package testutil_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

// This checks the error that a real exec returns, which the other test builds
// by hand.
func TestRetryWhileBusyOnAScriptOpenForWriting(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "script")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString("#!/bin/sh\n"); err != nil {
		t.Fatal(err)
	}

	calls := 0
	err = testutil.RetryWhileBusy(func() error {
		calls++
		err := exec.CommandContext(t.Context(), path).Run()
		// A process that a parallel test is starting can still hold a copy of
		// the open file, so the second call can find the script busy too.
		_ = f.Close()
		return err
	}, time.Millisecond, time.Minute)
	if err != nil || calls < 2 {
		t.Errorf("returned %v after %d calls, want success after the first", err, calls)
	}
}
