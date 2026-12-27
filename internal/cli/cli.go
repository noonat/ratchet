// Package cli is Ratchet's command line.
package cli

import (
	"fmt"
	"io"
)

// Process is what a command takes from the process that runs it. The command
// line reads nothing from the process itself, so a test passes buffers and
// values of its own (ENG-2).
type Process struct {
	// Args are the arguments after the program's name.
	Args   []string
	Stdout io.Writer
	Stderr io.Writer
	// Dir is the working directory.
	Dir string
	// Env is the environment, in the form os.Environ returns.
	Env []string
}

// Run runs one command and returns its exit code.
func Run(p Process) int {
	// The result of a write to standard error is dropped, because each such
	// write is on a path that already returns a nonzero code.
	if len(p.Args) == 1 && p.Args[0] == "--version" {
		if _, err := fmt.Fprintf(p.Stdout, "ratchet %s\n", version()); err != nil {
			_, _ = fmt.Fprintf(p.Stderr, "ratchet: writing the output: %v\n", err)
			return 1
		}
		return 0
	}
	_, _ = fmt.Fprintln(p.Stderr, "usage: ratchet --version")
	return 2
}
