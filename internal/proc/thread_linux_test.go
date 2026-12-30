package proc_test

import (
	"os"
	"strconv"
	"syscall"
	"time"
)

// firstThreadExits records the process's id, in the file, and ends the thread it
// runs on. The process ends 20 s later.
func firstThreadExits(file string) {
	go func() {
		// Recorded once the first thread has had time to go.
		leader := "/proc/self/task/" + strconv.Itoa(os.Getpid()) + "/environ"
		for {
			if content, err := os.ReadFile(leader); err != nil || len(content) == 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		_ = os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}()
	// This ends one thread, where syscall.Exit ends the process.
	_, _, _ = syscall.Syscall(syscall.SYS_EXIT, 0, 0, 0)
}
