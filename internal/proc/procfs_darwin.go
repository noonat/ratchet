package proc

import (
	"syscall"
	"unsafe"

	"github.com/noonat/ratchet/internal/errors"
)

// Another process's environment is not read on macOS, so no descendant that left
// its group is found (ENG-17).

func hasMark(int, string) bool { return false }

func marked(string) ([]int, error) { return nil, nil }

func holders(string) []string { return nil }

// awaitExit returns when the child has exited, and does not reap it. It watches
// with kqueue, because macOS's waitid also returns for a stopped child.
func awaitExit(pid int) error {
	queue, err := syscall.Kqueue()
	if err != nil {
		return errors.Wrap(err, "making a kernel queue")
	}
	defer func() { _ = syscall.Close(queue) }()

	var change syscall.Kevent_t
	syscall.SetKevent(&change, pid, syscall.EVFILT_PROC, syscall.EV_ADD)
	change.Fflags = syscall.NOTE_EXIT
	events := make([]syscall.Kevent_t, 1)
	for {
		n, err := syscall.Kevent(queue, []syscall.Kevent_t{change}, events, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err == nil && n == 1 && events[0].Flags&syscall.EV_ERROR != 0 {
			err = syscall.Errno(events[0].Data)
		}
		// A child that has exited already is not found.
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if err != nil || n == 1 {
			return errors.Wrapf(err, "watching process %d", pid)
		}
	}
}

// These are from sys/sysctl.h and sys/proc.h, for a 64-bit process.
const (
	ctlKern      = 1
	kernProc     = 14
	kernProcPID  = 1
	kernProcPgrp = 2
	// kinfoSizeBytes is the size of a struct kinfo_proc, and statAt the offset of
	// its p_stat.
	kinfoSizeBytes = 648
	statAt         = 36
	// sZomb is the p_stat of a process that waits to be reaped.
	sZomb = 5
)

// states returns the p_stat of each process that the kernel lists for the id,
// zombies among them.
func states(kind, id int) ([]byte, error) {
	mib := [4]int32{ctlKern, kernProc, int32(kind), int32(id)}
	read := func(to *byte, size *uintptr) error {
		_, _, errno := syscall.Syscall6(
			syscall.SYS___SYSCTL,
			uintptr(unsafe.Pointer(&mib[0])),
			uintptr(len(mib)),
			uintptr(unsafe.Pointer(to)),
			uintptr(unsafe.Pointer(size)),
			0,
			0,
		)
		if errno != 0 {
			return errors.Wrap(errno, "listing processes")
		}
		return nil
	}
	for {
		var size uintptr
		if err := read(nil, &size); err != nil {
			return nil, err
		}
		// Room for processes that start between the two calls.
		buffer := make([]byte, size+16*kinfoSizeBytes)
		size = uintptr(len(buffer))
		err := read(&buffer[0], &size)
		if errors.Is(err, syscall.ENOMEM) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if size%kinfoSizeBytes != 0 {
			return nil, errors.New("the kernel listed processes in an unknown form")
		}
		var found []byte
		for at := uintptr(0); at < size; at += kinfoSizeBytes {
			found = append(found, buffer[at+statAt])
		}
		return found, nil
	}
}

// hasExited reports whether the child has exited, whether or not it has been
// waited for.
func hasExited(pid int) bool {
	found, err := states(kernProcPID, pid)
	return err == nil && (len(found) == 0 || found[0] == sZomb)
}

// group asks whether a process group has a process that is still running.
type group struct {
	pgid int
}

func (g *group) live() (bool, error) {
	err := signalGroup(syscall.Kill, g.pgid, 0)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, syscall.ESRCH):
		return false, nil
	case !errors.Is(err, syscall.EPERM):
		return false, err
	}
	// A group of zombies gives EPERM, and so does one whose processes may not be
	// signaled. Those that are not zombies are reported.
	found, err := states(kernProcPgrp, g.pgid)
	if err != nil {
		return true, err
	}
	for _, state := range found {
		if state != sZomb {
			return true, nil
		}
	}
	return false, nil
}
