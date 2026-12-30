package gate_test

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/testutil"
)

// gateToKill is the argument that makes the test binary a process that runs a
// gate, for a test to kill.
const gateToKill = "gate-to-kill"

func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == slotHelper {
		os.Exit(runSlotHelper(os.Args[2], os.Args[3]))
	}
	if len(os.Args) == 4 && os.Args[1] == gateToKill {
		logs, dir := os.Args[2], os.Args[3]
		gate.Run(context.Background(), gate.Gate{
			Commands: []gate.Command{in(dir, "ps -o pgid= -p $$ >group; echo one; touch up; sleep 100")},
			Starter:  gate.Host{Env: os.Environ()},
			Log:      logTo(logs),
		})
		os.Exit(1)
	}
	// A signal that the suite was started with ignored, as HUP under nohup and
	// INT in a background job, stays ignored in the commands that the tests
	// run, which then cannot be ended by it. A handler gives them the default.
	for _, s := range []os.Signal{
		syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM,
		syscall.SIGUSR1,
		syscall.SIGUSR2,
		syscall.SIGPIPE,
		syscall.SIGALRM,
	} {
		if signal.Ignored(s) {
			signal.Notify(make(chan os.Signal, 1), s)
		}
	}
	testutil.Main(m)
}
