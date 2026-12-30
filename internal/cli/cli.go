// Package cli is Ratchet's command line.
package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
)

// Process is what a command takes from the process that runs it. The command
// line reads nothing from the process itself, so a test passes buffers and
// values of its own (ENG-2).
type Process struct {
	// Args are the arguments after the program's name.
	Args []string
	// Stdin tells a user from an agent by being a terminal or not (STA-3).
	// Nothing is read from it.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Dir is the working directory.
	Dir string
	// Env is the environment, in the form os.Environ returns.
	Env []string
	// TempDir is the folder for temporary files, which git needs.
	TempDir string
	// Interrupt returns a context that a signal to stop the process cancels, and
	// what ends the wait for one. With none, nothing cancels a command.
	Interrupt func() (context.Context, context.CancelFunc)
	// HoldPipes makes a write to a closed pipe return an error and not end the
	// process, and returns what ends that. A gate calls it, and with none, such a
	// write does what the writer does.
	HoldPipes func() (release func())
	// streams are set by Run.
	streams *streams
	// Git stands in for the installed git, and is nil outside tests.
	Git git.Git
}

// Run runs one command and returns its exit code.
func Run(p Process) int {
	p.streams = &streams{}
	p.Stdout = &pipeWriter{under: p.Stdout, streams: p.streams}
	p.Stderr = &pipeWriter{under: p.Stderr, streams: p.streams}
	o := optionsOf(p)
	warnings, err := run(context.Background(), p, &o)
	code := finish(p, o, warnings, err)
	p.streams.end()
	return code
}

func run(ctx context.Context, p Process, o *options) ([]error, error) {
	switch {
	case len(p.Args) == 1 && p.Args[0] == "--version":
		return nil, write(p, "ratchet "+version()+"\n")
	case len(p.Args) == 1 && p.Args[0] == "--help":
		return nil, write(p, help(""))
	}
	in, err := parse(p.Args)
	if err != nil {
		return nil, err
	}
	// The word --json can be another flag's value.
	o.json = in.has(flagJSON)
	if in.has(flagHelp) {
		return nil, write(p, help(in.command.name))
	}
	return dispatch(ctx, p, in)
}

// write writes the whole output at once, so that a failed write is one error.
func write(p Process, output string) error {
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
