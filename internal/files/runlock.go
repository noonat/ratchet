package files

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

// RunLock acquires a plan's lock, or returns the file for reading its holder.
// In the latter case acquired is false. A missing lock on a probe returns nil
// and acquired is true. The caller closes a returned lock or file.
func RunLock(ctx context.Context, state, plan string, exclusive, create bool) (file *os.File, acquired bool, err error) {
	if !filepath.IsAbs(plan) {
		return nil, false, errors.New("a run lock needs absolute plan and state paths")
	}
	real, err := filepath.EvalSymlinks(plan)
	if err != nil {
		return nil, false, errors.Wrap(err, "resolving "+plan)
	}
	return RunLockResolved(ctx, state, real, exclusive, create)
}

// RunLockResolved acquires a run lock for an already resolved plan path.
func RunLockResolved(ctx context.Context, state, real string, exclusive, create bool) (*os.File, bool, error) {
	if !filepath.IsAbs(real) || !filepath.IsAbs(state) {
		return nil, false, errors.New("a run lock needs absolute plan and state paths")
	}
	dir := filepath.Join(state, "runs")
	path := filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(real))))
	flags := openFlags
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, errors.Wrap(err, "creating the run lock folder")
		}
		flags = runOpenFlags
	}
	f, err := os.OpenFile(path, flags, 0o600)
	switch {
	case !create && errors.Is(err, fs.ErrNotExist):
		return nil, true, nil
	case err != nil:
		return nil, false, errors.Wrap(err, "opening the run lock")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		if err != nil {
			return nil, false, errors.Wrap(err, "checking the run lock")
		}
		return nil, false, errors.New(path + ": the run lock is not a regular file")
	}
	wait := 100 * time.Millisecond
	if exclusive {
		wait = time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		locked, err := tryRunLock(f, exclusive)
		switch {
		case err != nil:
			_ = f.Close()
			return nil, false, errors.WithMessage(err, path)
		case locked || !time.Now().Before(deadline):
			return f, locked, nil
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, false, errors.Wrap(ctx.Err(), "waiting for the run lock")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// ReleaseRunLock releases a held flock and closes its descriptor.
func ReleaseRunLock(file *os.File) {
	unlock(file)
	_ = file.Close()
}
