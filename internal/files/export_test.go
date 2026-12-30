package files

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

// These give a test the steps that a closed file makes fail, which no file of
// a write does.
var (
	KeepAccessList = keepAccessList
	ReadAccessList = readAccessList
)

// MovedWhenRemoved reads the file as a write does, removes it, and reports
// whether the check before a rename then starts the write over.
func MovedWhenRemoved(path string) (bool, error) {
	dir, name := filepath.Split(path)
	held, err := Writer{}.lockFolder(context.Background(), filepath.Clean(dir), time.Now(), time.Now())
	if err != nil {
		return false, err
	}
	defer held.release()
	before, err := held.read(name)
	if err != nil {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return false, errors.Wrap(err, "removing")
	}
	return errors.Is(held.unchanged(path, filepath.Clean(dir), name, before, false), errMoved), nil
}

// WithTimer returns the writer with after in place of time.After between the
// tries of a lock.
func WithTimer(w Writer, after func(time.Duration) <-chan time.Time) Writer {
	w.after = after
	return w
}
