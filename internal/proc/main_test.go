package proc_test

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// leaveGroup is the argument that makes the test binary a child which moves to
// its parent's process group, where a signal to its own group does not reach it.
const leaveGroup = "leave-group"

// leaveGroupDeaf is leaveGroup for a child that ignores SIGTERM.
const leaveGroupDeaf = "leave-group-deaf"

// leaveGroupLate is for a child that moves only when it gets SIGTERM, and
// ignores it from then on.
const leaveGroupLate = "leave-group-late"

// exitFirstThread is the argument that makes the test binary a process whose
// first thread exits while the others run.
const exitFirstThread = "exit-first-thread"

// newSession is the argument that makes the test binary leave its group for a
// session of its own, record its id and run a program. macOS has no setsid
// command.
const newSession = "new-session"

func init() {
	// The main goroutine then stays on the process's first thread.
	if len(os.Args) == 3 && os.Args[1] == exitFirstThread {
		runtime.LockOSThread()
	}
}

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == exitFirstThread {
		firstThreadExits(os.Args[2])
	}
	if len(os.Args) == 3 && (os.Args[1] == leaveGroup || os.Args[1] == leaveGroupDeaf) {
		if err := leave(os.Args[2], os.Args[1] == leaveGroupDeaf); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == leaveGroupLate {
		err := leaveWhenTold(os.Args[2])
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(os.Args) > 3 && os.Args[1] == newSession {
		err := runInASession(os.Args[2], os.Args[3:])
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	testutil.Main(m)
}

// runInASession returns only when it fails.
func runInASession(file string, command []string) error {
	if _, err := syscall.Setsid(); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return err
	}
	program, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	return syscall.Exec(program, command, os.Environ())
}
