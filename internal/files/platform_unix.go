//go:build linux || darwin

package files

import (
	"io/fs"
	"os"
	"syscall"

	"github.com/noonat/ratchet/internal/errors"
)

// canLock says that a lock excludes other processes, so a temporary file found
// under one has no live writer.
const canLock = true

// The flags keep an open from blocking when a FIFO has replaced the file since
// it was checked. probeFlags only asks whether the file can be written.
const (
	openFlags    = os.O_RDONLY | syscall.O_NONBLOCK
	runOpenFlags = os.O_RDWR | os.O_CREATE | syscall.O_NONBLOCK | syscall.O_NOFOLLOW
	probeFlags   = os.O_WRONLY | syscall.O_NONBLOCK
)

// tryLock takes an exclusive flock on f if no other open descriptor holds one.
func tryLock(f *os.File) (bool, error) {
	return tryRunLock(f, true)
}

func tryRunLock(f *os.File, exclusive bool) (bool, error) {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR) {
		return false, nil
	}
	return err == nil, errors.Wrap(err, "flock")
}

// unlock releases the lock before the descriptor is closed. A child process
// that was forked and has not reached its exec still has the descriptor, and
// closing alone would leave the lock held until then.
func unlock(f *os.File) {
	// The descriptor is closed next, which releases the lock in any case.
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// ownership returns the owner and group of a file and the number of names it
// has. known is false when the system does not say.
func ownership(info fs.FileInfo) (uid, gid int, names uint64, known bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	//nolint:unconvert // Nlink is uint16 on macOS.
	return int(stat.Uid), int(stat.Gid), uint64(stat.Nlink), true
}

// flushFolder flushes a folder, so that a rename in it survives a power loss.
func flushFolder(folder *os.File, sync func(*os.File) error) error {
	return sync(folder)
}
