//go:build !linux && !darwin

// Ratchet targets Linux and macOS. Elsewhere there is no flock, and the rename
// alone keeps a reader from a file that is half written.

package files

import (
	"io/fs"
	"os"

	"github.com/noonat/ratchet/internal/errors"
)

const canLock = false

const (
	openFlags    = os.O_RDONLY
	runOpenFlags = os.O_RDWR | os.O_CREATE
	probeFlags   = os.O_WRONLY
)

func tryLock(*os.File) (bool, error) { return true, nil }

func unlock(*os.File) {}

func ownership(fs.FileInfo) (uid, gid int, names uint64, known bool) {
	return 0, 0, 0, false
}

func flushFolder(*os.File, func(*os.File) error) error { return nil }

func tryRunLock(*os.File, bool) (bool, error) { return false, errors.New("flock is unavailable") }
