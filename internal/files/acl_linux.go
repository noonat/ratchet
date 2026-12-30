package files

import (
	"bytes"
	"os"
	"runtime"
	"strconv"
	"syscall"

	"github.com/noonat/ratchet/internal/errors"
)

// accessListAttribute is the extended attribute that holds a file's POSIX
// access list. With a list, the group bits of the mode are the list's mask, so
// the mode alone would give the owning group what the list gives a named user.
const accessListAttribute = "system.posix_acl_access"

// accessListLimitBytes is the largest value of an extended attribute.
const accessListLimitBytes = 64 * 1024

// descriptorPath returns a path that leads to the open file of f, whatever has
// taken its name since. The syscall package has the attribute calls for a path
// only, so without /proc a write of an existing file is refused, and so is one
// whose change would leave it as it is, because the list is read with the file.
func descriptorPath(f *os.File) string {
	return "/proc/self/fd/" + strconv.Itoa(int(f.Fd()))
}

// readAccessList returns the access list of f, and nil when it has none or the
// file system keeps none.
func readAccessList(f *os.File) ([]byte, error) {
	value := make([]byte, accessListLimitBytes)
	n, err := syscall.Getxattr(descriptorPath(f), accessListAttribute, value)
	// f stays open while its descriptor is used by number.
	runtime.KeepAlive(f)
	switch {
	case errors.Is(err, syscall.ENODATA), errors.Is(err, syscall.ENOTSUP):
		return nil, nil
	case err != nil:
		return nil, errors.Wrap(err, "reading the access list through /proc/self/fd")
	}
	return bytes.Clone(value[:n]), nil
}

// keepAccessList gives f the list, or with nil removes the one that a new file
// gets from the default list of its folder.
func keepAccessList(f *os.File, list []byte) error {
	var err error
	if len(list) > 0 {
		err = syscall.Setxattr(descriptorPath(f), accessListAttribute, list, 0)
	} else {
		err = syscall.Removexattr(descriptorPath(f), accessListAttribute)
		if errors.Is(err, syscall.ENODATA) || errors.Is(err, syscall.ENOTSUP) {
			err = nil
		}
	}
	runtime.KeepAlive(f)
	return errors.Wrap(err, "keeping the file's access list through /proc/self/fd")
}
