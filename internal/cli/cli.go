// Package cli is Ratchet's command line.
package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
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

const help = `usage: ratchet --version
       ratchet --help
`

// Run runs one command and returns its exit code.
func Run(p Process) int {
	return finish(p, optionsOf(p), nil, run(p))
}

func run(p Process) error {
	var output string
	switch {
	case len(p.Args) == 1 && p.Args[0] == "--version":
		output = "ratchet " + version() + "\n"
	case len(p.Args) == 1 && p.Args[0] == "--help":
		output = help
	default:
		return usage(p.Args)
	}
	if _, err := io.WriteString(p.Stdout, output); err != nil {
		return errors.Wrap(err, "writing the output")
	}
	return nil
}

// usage refuses arguments that are not a command, and says what was wrong
// (AGC-5).
func usage(args []string) error {
	words := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--json" })
	var message string
	switch {
	case len(words) == 0:
		message = "no command was given"
	case words[0] == "--version" || words[0] == "--help":
		// Either takes no other argument, --json included.
		extra := args[0]
		if extra == words[0] {
			extra = args[1]
		}
		message = fmt.Sprintf("unexpected argument %q with %s", extra, words[0])
	case strings.HasPrefix(words[0], "-"):
		message = fmt.Sprintf("unknown flag %q", words[0])
	default:
		message = fmt.Sprintf("unknown command %q", words[0])
	}
	return &api.Refusal{Code: api.CodeUsage, Message: message, Fix: []string{"ratchet --help"}}
}
