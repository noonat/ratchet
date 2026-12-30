//go:build linux || darwin

package proc

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

const stopPollDuration time.Duration = 10 * time.Millisecond

// newMark returns a variable that no other child has. Each child has a name of
// its own, not one name with an id as its value, so that a Ratchet that a marked
// child runs adds its mark and keeps the outer one.
func newMark() string {
	// Read fails only when the system has no random source, and then it panics.
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return "_RATCHET_CHILD_" + hex.EncodeToString(id) + "=1"
}

// signalGroup sends the signal to every process of the group. It refuses an id
// that names more than a child's group: kill(0) signals Ratchet's own group,
// and kill(-1) every process the user has. kill is syscall.Kill, and a test
// passes one that only records.
func signalGroup(kill func(int, syscall.Signal) error, pgid int, sig syscall.Signal) error {
	if pgid <= 1 {
		return errors.New("refusing to signal process group " + strconv.Itoa(pgid))
	}
	return errors.Wrapf(kill(-pgid, sig), "signaling process group %d", pgid)
}

// signalMarked signals the process if it still has the mark, and reports whether
// it did. FindProcess holds a
// handle to the process on Linux 5.4 and later, so that the process whose
// environment is read is the one that gets the signal, even if its id is reused
// in between. Without such a handle, an id reused between the read and the
// signal would reach another process.
func signalMarked(pid int, mark string, sig syscall.Signal) (sent bool, err error) {
	if pid <= 1 || pid == os.Getpid() || mark == "" {
		return false, errors.New("refusing to signal process " + strconv.Itoa(pid))
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false, errors.Wrapf(err, "finding process %d", pid)
	}
	defer func() { _ = process.Release() }()
	if !hasMark(pid, mark) {
		return false, nil
	}
	err = process.Signal(sig)
	if errors.Is(err, os.ErrProcessDone) {
		return false, nil
	}
	return err == nil, errors.Wrapf(err, "signaling process %d", pid)
}

// finder is how stop finds and signals the marked processes. A test passes one
// that stands for processes a real scan cannot give on demand.
type finder struct {
	marked func(mark string) ([]int, error)
	signal func(pid int, mark string, sig syscall.Signal) (bool, error)
}

// stop sends SIGTERM to the group, when pgid is not 0, and to every process with
// the mark, when it is not empty. What is still running killAfter later gets
// SIGKILL. It returns when none is left, or with the ids of those that a scan
// still finds when the scan began killWaitDuration after the last process had its first
// SIGKILL, or killLimitDuration after the first of all did. The waits count from when a
// SIGKILL was sent, not from when it was due, because a scan can take longer
// than the wait on a loaded machine.
//
// pgid is also the id of the child, which the caller has not waited for. A child
// that has moved to another group is signaled by that id.
func (f finder) stop(pgid int, mark string, killAfter time.Duration) (left []int, err error) {
	// The first failure is returned after the rest has been tried. A process
	// that is gone is not a failure.
	note := func(e error) {
		if err == nil && e != nil && !errors.Is(e, syscall.ESRCH) {
			err = e
		}
	}
	members := group{pgid: pgid}
	hasGroup, outside := false, false
	// told says that the child has had a SIGTERM, through its group or by its id.
	told := false
	terminated := map[int]struct{}{}
	// signal signals the group. Where a group of zombies cannot be signaled, a
	// second look says whether anything was missed.
	signal := func(sig syscall.Signal) {
		e := signalGroup(syscall.Kill, pgid, sig)
		if errors.Is(e, syscall.EPERM) {
			if live, le := members.live(); le == nil && !live {
				return
			}
		}
		note(e)
	}
	if pgid != 0 {
		// The child can have been reaped already, and then the id of an empty
		// group can be another's.
		live, e := members.live()
		note(e)
		hasGroup = live || e != nil
		// pgid is above 1 here, or live would have refused it.
		own, e := syscall.Getpgid(pgid)
		told = pgid > 1 && e == nil && own == pgid
		// The child has the signal through its group, so it gets no second one
		// by its mark, though it leaves the group on the first.
		if told && hasGroup {
			terminated[pgid] = struct{}{}
		}
	}
	// A marked process that leaves the group before a scan has seen it there gets a
	// SIGTERM by its id, which is its second if the first made it leave. The child
	// does not, since it is known to be in the group.
	if hasGroup {
		signal(syscall.SIGTERM)
	}
	// deadline is set when the first SIGTERMs have been sent. Set earlier, a
	// slow scan on a loaded machine could pass it before anything had one.
	var deadline time.Time
	// killed holds what has been sent SIGKILL, a group as its id negated, and
	// firstKill and lastKill are when the first and the latest of them had their
	// first.
	killed := map[int]struct{}{}
	var firstKill, lastKill time.Time
	kill := func(id int) {
		if _, alreadyKilled := killed[id]; alreadyKilled {
			return
		}
		killed[id] = struct{}{}
		lastKill = time.Now()
		if firstKill.IsZero() {
			firstKill = lastKill
		}
	}
	empty := 0
	for {
		began := time.Now()
		// A group with no live process is never signaled again, because its id
		// can then be given to another.
		if hasGroup {
			live, e := members.live()
			note(e)
			hasGroup = live || e != nil
		}
		found, e := f.marked(mark)
		if e != nil {
			note(e)
		}
		past := !deadline.IsZero() && !time.Now().Before(deadline)
		// The child can move to another group at any time, also when it gets the
		// SIGTERM. It is not waited for, so its id is still its own.
		outside = false
		if pgid > 1 && !hasExited(pgid) {
			if own, e := syscall.Getpgid(pgid); e == nil && own != pgid {
				outside = true
				if !told {
					told = true
					terminated[pgid] = struct{}{}
					note(syscall.Kill(pgid, syscall.SIGTERM))
				}
				if past {
					note(syscall.Kill(pgid, syscall.SIGKILL))
					kill(pgid)
				}
			}
		}
		for _, pid := range found {
			_, alreadyTerminated := terminated[pid]
			switch {
			case past:
				_, e := f.signal(pid, mark, syscall.SIGKILL)
				note(e)
				kill(pid)
			case alreadyTerminated:
			default:
				// The group's own members have the SIGTERM already, and a second
				// one can end a handler that is cleaning up.
				if own, e := syscall.Getpgid(pid); hasGroup && e == nil && own == pgid {
					terminated[pid] = struct{}{}
					continue
				}
				// One that shows no mark now, in the middle of an exec, is tried
				// again.
				sent, e := f.signal(pid, mark, syscall.SIGTERM)
				if sent {
					terminated[pid] = struct{}{}
				}
				note(e)
			}
		}
		if past && hasGroup {
			signal(syscall.SIGKILL)
			kill(-pgid)
		}
		if deadline.IsZero() {
			deadline = time.Now().Add(killAfter)
		}
		// A process that is in the middle of an exec shows no environment, so
		// one scan that finds nothing is not enough.
		if len(found) == 0 && !hasGroup && !outside {
			empty++
			if empty == 2 || mark == "" {
				return nil, err
			}
		} else {
			empty = 0
		}
		// What this pass found can be reported only if it looked after the wait.
		if !firstKill.IsZero() && (began.Sub(lastKill) >= killWaitDuration || began.Sub(firstKill) >= killLimitDuration) {
			if hasGroup {
				found = append(found, -pgid)
			}
			if outside && !slices.Contains(found, pgid) {
				found = append(found, pgid)
			}
			slices.Sort(found)
			return found, err
		}
		time.Sleep(stopPollDuration)
	}
}
