package files

import (
	"os"

	"github.com/noonat/ratchet/internal/errors"
)

// TrySlotLock opens a slot file and tries its exclusive flock without waiting.
// If it is held, the returned file can be read for its holder's metadata.
// The caller closes the file in either case.
func TrySlotLock(path string) (*os.File, bool, error) {
	f, err := os.OpenFile(path, runOpenFlags, 0o600)
	if err != nil {
		return nil, false, errors.Wrap(err, "opening the gate slot")
	}
	info, err := f.Stat()
	switch {
	case err != nil:
		_ = f.Close()
		return nil, false, errors.Wrap(err, "checking the gate slot")
	case !info.Mode().IsRegular():
		_ = f.Close()
		return nil, false, errors.New(path + ": the gate slot is not a regular file")
	}
	got, err := tryRunLock(f, true)
	if err != nil {
		_ = f.Close()
		return nil, false, errors.WithMessage(err, path)
	}
	return f, got, nil
}
