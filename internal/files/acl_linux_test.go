package files_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

const (
	accessList  = "system.posix_acl_access"
	defaultList = "system.posix_acl_default"
)

// The tags and permissions of the entries of a POSIX access list, as
// <linux/posix_acl.h> numbers them.
const (
	aclTagOwner = 0x01
	aclTagUser  = 0x02
	aclTagGroup = 0x04
	aclTagMask  = 0x10
	aclTagOther = 0x20
)

// accessFor returns the value of a list that gives the owner and the user
// "nobody" the permissions, and the group and everyone else none.
func accessFor(nobody uint16) []byte {
	value := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range []struct {
		tag         uint16
		permissions uint16
		id          uint32
	}{
		{
			tag:         aclTagOwner,
			permissions: 6,
			id:          ^uint32(0),
		},
		{
			tag:         aclTagUser,
			permissions: nobody,
			id:          65534,
		},
		{
			tag:         aclTagGroup,
			permissions: 0,
			id:          ^uint32(0),
		},
		{
			tag:         aclTagMask,
			permissions: nobody,
			id:          ^uint32(0),
		},
		{
			tag:         aclTagOther,
			permissions: 0,
			id:          ^uint32(0),
		},
	} {
		value = binary.LittleEndian.AppendUint16(value, entry.tag)
		value = binary.LittleEndian.AppendUint16(value, entry.permissions)
		value = binary.LittleEndian.AppendUint32(value, entry.id)
	}
	return value
}

// setList sets the list itself, because setfacl may be missing.
func setList(t *testing.T, path, attribute string, value []byte) {
	t.Helper()
	err := syscall.Setxattr(path, attribute, value, 0)
	if errors.Is(err, syscall.ENOTSUP) {
		t.Skip("the file system has no access lists")
	}
	must(t, err)
}

// listOf returns the file's access list, and nil when it has none.
func listOf(t *testing.T, path string) []byte {
	t.Helper()
	value := make([]byte, 1024)
	n, err := syscall.Getxattr(path, accessList, value)
	if errors.Is(err, syscall.ENODATA) {
		return nil
	}
	must(t, err)
	return value[:n]
}

// With a list, the group bits of the mode are the list's mask. A new file
// without the list would give them to the owning group.
func TestAWriteKeepsTheAccessList(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/8")
	_, plan := folderWith(t)
	must(t, os.Chmod(plan, 0o600))
	setList(t, plan, accessList, accessFor(6))
	mode := statOf(t, plan).Mode()

	must(t, files.Writer{}.Write(t.Context(), plan, adds("two")))

	holds(t, plan, "one\ntwo\n")
	if got := listOf(t, plan); !bytes.Equal(got, accessFor(6)) {
		t.Errorf("list %x, want %x", got, accessFor(6))
	}
	if got := statOf(t, plan).Mode(); got != mode {
		t.Errorf("mode %v, want %v", got, mode)
	}
}

// A new file in a folder with a default list gets that list, which can let a
// user read a file that they could not.
func TestAWriteAddsNoAccessList(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-1/8")
	dir, plan := folderWith(t)
	must(t, os.Chmod(plan, 0o640))
	setList(t, dir, defaultList, accessFor(4))

	must(t, files.Writer{}.Write(t.Context(), plan, adds("two")))

	if got := listOf(t, plan); got != nil {
		t.Errorf("list %x", got)
	}
	if got := statOf(t, plan).Mode(); got != 0o640 {
		t.Error("mode", got)
	}

	// A file that replaces none gets what any new file of the folder does.
	made := filepath.Join(dir, "new.md")
	must(t, files.Writer{}.Create(t.Context(), made, adds("new")))
	if listOf(t, made) == nil {
		t.Error("the new file has no list")
	}
}

// The list can change while the mode and the bytes stay.
func TestAnAccessListChangedDuringAWriteIsKept(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	setList(t, plan, accessList, accessFor(6))
	other := accessFor(6)
	// The owning group's entry is the third, after 4 bytes of version.
	other[4+2*8+2] = 4

	w := atStep(files.StepWritten, func() { setList(t, plan, accessList, other) })
	must(t, w.Write(t.Context(), plan, adds("two")))

	holds(t, plan, "one\ntwo\n")
	if got := listOf(t, plan); !bytes.Equal(got, other) {
		t.Errorf("list %x, want %x", got, other)
	}
}

func TestAListThatCannotBeKeptIsAnError(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	f, err := os.Open(plan)
	must(t, err)
	must(t, f.Close())

	for name, list := range map[string][]byte{"setting": accessFor(6), "removing": nil} {
		if err := files.KeepAccessList(f, list); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A list that could not be read is not taken for no list, which the write would
// then drop. The error says what the read goes through.
func TestAListThatCannotBeReadIsAnError(t *testing.T) {
	t.Parallel()
	_, plan := folderWith(t)
	f, err := os.Open(plan)
	must(t, err)
	must(t, f.Close())

	list, err := files.ReadAccessList(f)
	if err == nil || list != nil || !strings.Contains(err.Error(), "/proc") {
		t.Errorf("%x, %v", list, err)
	}
	if err := files.KeepAccessList(f, nil); err == nil || !strings.Contains(err.Error(), "/proc") {
		t.Errorf("removing: %v", err)
	}
}
