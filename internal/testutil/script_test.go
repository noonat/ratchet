package testutil_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestWriteScriptRunsTheScriptOnce(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// A nonzero exit is not a failure to write the script.
	testutil.WriteScript(t, filepath.Join(dir, "script"), "#!/bin/sh\necho run >>runs\nexit 3\n")
	runs, err := os.ReadFile(filepath.Join(dir, "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if string(runs) != "run\n" {
		t.Errorf("the script's runs were %q, want one", runs)
	}
}

// Not parallel: it changes the working directory, which Go does not allow a
// parallel test to do.
func TestWriteScriptWithARelativePath(t *testing.T) {
	for _, path := range []string{"true", "folder/script"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			testutil.WriteScript(t, path, "#!/bin/sh\necho run >>runs\n")
			runs, err := os.ReadFile(filepath.Join(dir, filepath.Dir(path), "runs"))
			if err != nil || string(runs) != "run\n" {
				t.Errorf("the script's runs were %q, %v, want one", runs, err)
			}
		})
	}
}

func TestRetryWhileBusy(t *testing.T) {
	t.Parallel()

	busy := &os.PathError{Op: "fork/exec", Path: "script", Err: syscall.ETXTBSY}
	missing := &os.PathError{Op: "fork/exec", Path: "script", Err: syscall.ENOENT}
	tests := []struct {
		name string
		// errs are what the first calls return. Later calls return the last.
		errs  []error
		calls int
		want  error
	}{
		{
			name:  "busy twice",
			errs:  []error{busy, busy, nil},
			calls: 3,
		},
		{
			name:  "another error",
			errs:  []error{missing},
			calls: 1,
			want:  missing,
		},
		{
			name:  "a nonzero exit",
			errs:  []error{&exec.ExitError{}},
			calls: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			err := testutil.RetryWhileBusy(func() error {
				calls++
				return tt.errs[min(calls, len(tt.errs))-1]
			}, time.Millisecond, time.Minute)
			if err != tt.want || calls != tt.calls {
				t.Errorf("returned %v after %d calls, want %v after %d", err, calls, tt.want, tt.calls)
			}
		})
	}

	t.Run("busy until the limit", func(t *testing.T) {
		t.Parallel()
		calls := 0
		err := testutil.RetryWhileBusy(func() error {
			calls++
			return busy
		}, time.Millisecond, 50*time.Millisecond)
		if err != busy || calls < 2 {
			t.Errorf("returned %v after %d calls, want the busy error after several", err, calls)
		}
	})

	if testutil.ScriptRetryInterval != 20*time.Millisecond || testutil.ScriptRetryLimit != 5*time.Second {
		t.Errorf("retries every %s for %s, want 20ms for 5s", testutil.ScriptRetryInterval, testutil.ScriptRetryLimit)
	}
}
