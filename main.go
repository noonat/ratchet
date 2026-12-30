// Command ratchet drives plans: ordered lists of commit-sized steps that close
// only when their checks pass.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/noonat/ratchet/internal/cli"
)

func main() {
	// Dir is empty when the working directory cannot be read, such as after it
	// was removed. --version does not need it.
	dir, _ := os.Getwd()
	os.Exit(cli.Run(cli.Process{
		Args:   os.Args[1:],
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Dir:    dir,
		Env:    os.Environ(),
		// An operation that runs git makes its temporary files here.
		TempDir: os.TempDir(),
		HoldPipes: func() func() {
			// With the signal asked for, the runtime does not end the process on
			// a write to standard output or standard error. Nothing reads the
			// channel.
			closed := make(chan os.Signal, 1)
			signal.Notify(closed, syscall.SIGPIPE)
			return func() { signal.Stop(closed) }
		},
		Interrupt: func() (context.Context, context.CancelFunc) {
			return signal.NotifyContext(context.Background(), stopSignals()...)
		},
	}))
}

// stopSignals are the signals that cancel a gate. INT and HUP stay ignored in a
// process that was started so, as nohup does with HUP. For TERM, Go installs its
// own handler at the start and signal.Ignored reports false.
func stopSignals() []os.Signal {
	// NotifyContext with no signal would cancel on every one.
	signals := []os.Signal{syscall.SIGTERM}
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGHUP} {
		if !signal.Ignored(s) {
			signals = append(signals, s)
		}
	}
	return signals
}
