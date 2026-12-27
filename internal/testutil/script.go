package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const (
	scriptRetryInterval = 20 * time.Millisecond
	scriptRetryLimit    = 5 * time.Second
)

// WriteScript writes an executable script, whose content starts with its "#!"
// line, and runs it once with no arguments (ENG-8). Whatever the script does
// happens in that run too, and its exit code is ignored.
//
// On Linux a script just written can fail to start with "text file busy",
// while a process that another test is starting still has it open for writing.
// On macOS a new script's first start can take seconds. Running it here means
// that neither happens inside a wait the test measures.
func WriteScript(t testing.TB, path, content string) {
	t.Helper()
	if err := writeScript(path, content); err != nil {
		t.Fatal(err)
	}
}

func writeScript(path, content string) error {
	// exec.Command looks a bare name up on the path, and would find another
	// program. A relative path would be read from the script's own folder.
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		return err
	}
	return retryWhileBusy(func() error {
		cmd := exec.Command(path)
		cmd.Dir = filepath.Dir(path)
		return cmd.Run()
	}, scriptRetryInterval, scriptRetryLimit)
}

// retryWhileBusy calls run until it returns something other than "text file
// busy", or until the limit has passed. A nonzero exit is not an error here,
// because the script started.
func retryWhileBusy(run func() error, interval, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		err := run()
		if _, ok := err.(*exec.ExitError); ok {
			return nil
		}
		pathErr, ok := err.(*os.PathError)
		if !ok || pathErr.Err != syscall.ETXTBSY || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(interval)
	}
}
