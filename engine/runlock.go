package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
)

// RunLocks checks and acquires locks under a machine state directory.
type RunLocks struct {
	// Dir is the machine state directory that holds run locks.
	Dir string
}

type runHolder struct {
	api.Run
	Path string `json:"path"`
}

// Active checks for a run without creating files or directories.
func (l RunLocks) Active(file string) (*api.Run, error) {
	run, release, err := l.lock(context.Background(), file, false)
	release()
	return run, err
}

// Acquire obtains the exclusive run lock and records its holder. Release
// empties the file and unlocks it. A competing run gets a refusal.
func (l RunLocks) Acquire(ctx context.Context, file string, pid int, started time.Time) (func() error, error) {
	if !filepath.IsAbs(file) {
		return nil, lockIO(errors.New("a run lock needs an absolute plan path"))
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return nil, lockIO(errors.Wrap(err, "resolving "+file))
	}
	handle, acquired, err := files.RunLockResolved(ctx, l.Dir, real, true, true)
	if err != nil {
		return nil, lockIO(err)
	}
	if !acquired {
		holder := readRunHolder(handle)
		_ = handle.Close()
		return nil, &api.Refusal{Code: api.CodeRunActive, Path: cmp.Or(holder.Path, file), Message: "a run already holds the plan" + holderText(&holder.Run)}
	}
	err = handle.Truncate(0)
	if err == nil {
		err = json.NewEncoder(handle).Encode(runHolder{Run: api.Run{PID: &pid, Started: stamp(started)}, Path: real})
	}
	if err != nil {
		files.ReleaseRunLock(handle)
		return nil, lockIO(errors.Wrap(err, "writing the run holder"))
	}
	return sync.OnceValue(func() error {
		defer files.ReleaseRunLock(handle)
		if err := handle.Truncate(0); err != nil {
			return lockIO(errors.Wrap(err, "clearing the run holder"))
		}
		return nil
	}), nil
}

func readRunHolder(f *os.File) runHolder {
	var holder runHolder
	if err := json.NewDecoder(io.LimitReader(f, 64*1024)).Decode(&holder); err != nil {
		return runHolder{}
	}
	return holder
}

func (l RunLocks) lock(ctx context.Context, file string, create bool) (*api.Run, func(), error) {
	nop := func() {}
	lock := files.RunLock
	if create {
		lock = files.RunLockResolved
	}
	handle, acquired, err := lock(ctx, l.Dir, file, false, create)
	switch {
	case err != nil:
		return nil, nop, err
	case handle == nil:
		return nil, nop, nil
	case acquired:
		return nil, func() { files.ReleaseRunLock(handle) }, nil
	}
	holder := readRunHolder(handle)
	_ = handle.Close()
	return &holder.Run, nop, nil
}

func lockIO(err error) *api.Refusal {
	return &api.Refusal{Code: api.CodeIO, Message: "cannot tell whether a run holds the plan: " + err.Error()}
}

func holderText(run *api.Run) string {
	if run.PID == nil {
		return ""
	}
	return fmt.Sprintf(" (process %d, started %s)", *run.PID, run.Started)
}

func (e Engine) holdForWrite(ctx context.Context, file string) (*api.Run, func(), error) {
	if e.RunLocks != nil {
		return e.RunLocks.lock(ctx, file, true)
	}
	run, err := e.activeRun(file)
	return run, func() {}, err
}

// withRunGuard checks the actual target while each attempt holds its folder
// lock. The shared run lock is kept until the attempt finishes.
func (e Engine) withRunGuard(refuse func(*api.Run) *api.Refusal) Engine {
	e.writer.Guard = func(ctx context.Context, file string) (func(), error) {
		run, release, err := e.holdForWrite(ctx, file)
		switch {
		case err != nil:
			return release, lockIO(err)
		case run != nil:
			return release, refuse(run)
		default:
			return release, nil
		}
	}
	return e
}

func (e Engine) activeRun(file string) (*api.Run, error) {
	if e.RunLocks != nil {
		return e.RunLocks.Active(file)
	}
	if e.Run != nil {
		return e.Run(file) //nolint:wrapcheck // The caller supplies the lock check.
	}
	return nil, nil
}
