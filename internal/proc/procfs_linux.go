package proc

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/noonat/ratchet/internal/errors"
)

// processes returns the id of every process. /proc/<pid> lists processes, and
// not their other threads.
func processes() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, errors.Wrap(err, "listing the running processes")
	}
	var pids []int
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// environHasMark reports whether the content of an environ file, variables that
// each end in a zero byte, holds the mark as one whole variable.
func environHasMark(environ []byte, mark string) bool {
	if mark == "" {
		return false
	}
	for v := range bytes.SplitSeq(environ, []byte{0}) {
		if string(v) == mark {
			return true
		}
	}
	return false
}

// hasMark reports whether the process has the mark. A process whose environment
// cannot be read does not: it has exited, it is another user's, or it has made
// itself undumpable, as a setuid program is, and then Ratchet cannot find it.
func hasMark(pid int, mark string) bool {
	dir := "/proc/" + strconv.Itoa(pid)
	environ, err := os.ReadFile(dir + "/environ")
	if err == nil && len(environ) > 0 {
		return environHasMark(environ, mark)
	}
	// A process whose first thread has exited shows no environment there, and
	// runs on in its other threads, which do.
	if s, ok := readStat(pid); !ok || !s.running() {
		return false
	}
	threads, err := os.ReadDir(dir + "/task")
	if err != nil {
		return false
	}
	for _, t := range threads {
		environ, err := os.ReadFile(dir + "/task/" + t.Name() + "/environ")
		if err == nil && environHasMark(environ, mark) {
			return true
		}
	}
	return false
}

// marked returns the running processes that have the mark, without Ratchet's
// own.
func marked(mark string) ([]int, error) {
	if mark == "" {
		return nil, nil
	}
	pids, err := processes()
	if err != nil {
		return nil, err
	}
	var found []int
	for _, pid := range pids {
		if pid > 1 && pid != os.Getpid() && hasMark(pid, mark) {
			found = append(found, pid)
		}
	}
	return found, nil
}

// holders describes the running processes that have the mark. A list that cannot
// be read is left empty, since the caller has its error already.
func holders(mark string) []string {
	pids, _ := marked(mark)
	var found []string
	for _, pid := range pids {
		name, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
		if err == nil {
			found = append(found, strconv.Itoa(pid)+" ("+strings.TrimSuffix(string(name), "\n")+")")
		}
	}
	return found
}

// group asks whether a process group has a process that is still running. A
// zombie is not: it has exited and only waits for its parent.
type group struct {
	pgid int
	// member is a process that was running at the last call, which is read
	// first so that a poll does not read every process.
	member int
}

func (g *group) live() (bool, error) {
	// An empty group is the usual answer after a signal, and costs no scan.
	if err := signalGroup(syscall.Kill, g.pgid, 0); errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if g.has(g.member) {
		return true, nil
	}
	pids, err := processes()
	if err != nil {
		return false, err
	}
	for _, pid := range pids {
		if g.has(pid) {
			g.member = pid
			return true, nil
		}
	}
	return false, nil
}

// has reports whether the process is running in the group. One that cannot be
// read has exited.
func (g *group) has(pid int) bool {
	if pid <= 0 {
		return false
	}
	s, ok := readStat(pid)
	return ok && s.pgrp == g.pgid && s.running()
}

// stat is what proc reads of a process's stat file.
type stat struct {
	state   string
	pgrp    int
	threads int
}

// running reports whether the process has not exited. Its state is that of its
// first thread, which shows Z once it has exited while others still run.
func (s stat) running() bool {
	return (s.state != "Z" && s.state != "X") || s.threads > 1
}

func readStat(pid int) (stat, bool) {
	content, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return stat{}, false
	}
	return parseStat(string(content))
}

// parseStat reads a stat file. The program's name, in parentheses before the
// fields, can hold spaces and parentheses.
func parseStat(content string) (stat, bool) {
	end := strings.LastIndexByte(content, ')')
	if end < 0 {
		return stat{}, false
	}
	// state, ppid and pgrp are first, and num_threads is the 18th.
	fields := strings.Fields(content[end+1:])
	if len(fields) < 18 {
		return stat{}, false
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return stat{}, false
	}
	threads, err := strconv.Atoi(fields[17])
	return stat{state: fields[0], pgrp: pgrp, threads: threads}, err == nil
}

// pPid tells waitid to wait for one process.
const pPid = 1

// waitid reports whether the child has exited, and leaves it to be waited for.
// The kernel reports a process only when every thread of it has exited.
func waitid(pid, options int) (bool, error) {
	// The kernel fills a siginfo_t of 128 bytes, whose first field is the signal
	// number. It is zero when there is nothing to report.
	var info struct {
		signo int32
		_     int32
		_     [15]uint64
	}
	for {
		_, _, errno := syscall.Syscall6(
			syscall.SYS_WAITID,
			pPid,
			uintptr(pid),
			uintptr(unsafe.Pointer(&info)),
			uintptr(syscall.WEXITED|syscall.WNOWAIT|options),
			0,
			0,
		)
		switch errno {
		case 0:
			return info.signo != 0, nil
		case syscall.EINTR:
		default:
			return false, errors.Wrapf(errno, "waiting for process %d", pid)
		}
	}
}

// awaitExit returns when the child has exited, and does not reap it.
func awaitExit(pid int) error {
	_, err := waitid(pid, 0)
	return err
}

// hasExited reports whether the child has exited. One that has been waited for
// is no child any more, and has.
func hasExited(pid int) bool {
	exited, err := waitid(pid, syscall.WNOHANG)
	return exited || errors.Is(err, syscall.ECHILD)
}
