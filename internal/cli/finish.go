package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
)

// options are what decides how a command's end is printed.
type options struct {
	json bool
	// debug adds each error's stack (ENG-6).
	debug bool
}

func optionsOf(p Process) options {
	debug := ""
	for _, v := range p.Env {
		if value, ok := strings.CutPrefix(v, "RATCHET_DEBUG="); ok {
			debug = value
		}
	}
	return options{json: slices.Contains(p.Args, "--json"), debug: debug == "1"}
}

// finish prints a command's warnings and then its error, and returns the exit
// code. Warnings go to standard error, so that JSON on standard output keeps its
// shape, and do not change the code (ENG-6).
//
// The result of a write to standard error is dropped, because there is nowhere
// else to report it.
func finish(p Process, o options, warnings []error, err error) int {
	for _, w := range warnings {
		_, _ = fmt.Fprintf(p.Stderr, "warning: %s\n", o.line(w))
	}
	if err == nil {
		return 0
	}

	// A refusal that was wrapped is printed without the added context. It is
	// not an error in the sense of ENG-6: its own message says what stopped the
	// command (AGC-10), and the JSON object has no field for a chain of
	// contexts, so the text does not have one either.
	if errors.Is(err, errFindings) {
		return 1
	}
	// The reader of a pipe that stopped reading, as head does, is not told so.
	// The command did not print all of its output, so it has not succeeded.
	if errors.Is(err, syscall.EPIPE) {
		return 1
	}
	// The command has printed its document, so these are text with --json too:
	// standard output holds one document.
	var failed failures
	if errors.As(err, &failed) {
		for _, each := range failed {
			var refusal *api.Refusal
			if errors.As(each, &refusal) {
				_, _ = fmt.Fprint(p.Stderr, refusalText(refusal))
			} else {
				_, _ = fmt.Fprintf(p.Stderr, "ratchet: %s\n", o.errorText(each))
			}
		}
		return 1
	}
	var refusal *api.Refusal
	if !errors.As(err, &refusal) {
		// AGC-10 has no code for this, so there is no JSON for it either.
		_, _ = fmt.Fprintf(p.Stderr, "ratchet: %s\n", o.errorText(err))
		return 1
	}
	code := 1
	if refusal.Code == api.CodeUsage {
		code = 2
	}
	if !o.json {
		_, _ = fmt.Fprint(p.Stderr, refusalText(refusal))
		return code
	}
	if err := writeJSON(p, api.ErrorDocument{Error: refusal}); err != nil {
		if !errors.Is(err, syscall.EPIPE) {
			_, _ = fmt.Fprintf(p.Stderr, "ratchet: %s\n", o.errorText(err))
		}
	}
	return code
}

// writeJSON writes one document on one line.
func writeJSON(p Process, document any) error {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	// A fix such as -m <reason> is read by people too.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(document); err != nil {
		return errors.Wrap(err, "writing the output")
	}
	return write(p, safeJSON(b.String()))
}

// line is an error as it is printed. Its message can hold the name of a file or
// a folder, so it is kept to one line. The stack that debug adds has lines of
// its own.
func (o options) line(err error) string {
	message := err.Error()
	stack := strings.TrimPrefix(o.describe(err), message)
	return safe(message) + safeLines(stack)
}

// errorText is an error that stopped a command, as it is printed. Outside debug
// it is kept to one line, so that no name in it can start a line that reads as
// Ratchet's own.
func (o options) errorText(err error) string {
	if !o.debug {
		return safe(err.Error())
	}
	return safeLines(o.describe(err))
}

// describe returns the chain of contexts and the cause, and with debug what
// %+v adds after them. %+v begins with a header of one line, which holds only
// the first line of each message in the chain and can replace ‹ and › (see
// internal/errors). So the header is dropped, and the whole message is printed
// in its place.
func (o options) describe(err error) string {
	message := err.Error()
	if !o.debug {
		return message
	}
	verbose := fmt.Sprintf("%+v", err)
	// An error with nothing to add prints as its message alone, which can
	// itself have a line that starts with "(1)".
	if verbose == message {
		return message
	}
	if i := strings.Index(verbose, "\n(1)"); i >= 0 {
		return message + verbose[i:]
	}
	return message
}

// refusalText is a refusal as text: where the problem is and what it is, then
// each thing it names, then each command that fixes it on a line of its own.
func refusalText(r *api.Refusal) string {
	var b strings.Builder
	b.WriteString("ratchet: ")
	// A message about an absolute path gives it, and its line where it has one.
	said := filepath.IsAbs(r.Path) && strings.Contains(r.Message, r.Path)
	if r.Path != "" && !said {
		b.WriteString(safe(r.Path) + ":")
		if r.Line != 0 {
			b.WriteString(strconv.Itoa(r.Line) + ":")
		}
		b.WriteString(" ")
	}
	b.WriteString(safe(r.Message) + "\n")
	for _, item := range r.Items {
		fields := slices.DeleteFunc([]string{item.ID, item.Title, item.Path}, func(s string) bool { return s == "" })
		if item.Count != nil {
			fields = append(fields, "("+strconv.Itoa(*item.Count)+")")
		}
		b.WriteString("  " + safe(strings.Join(fields, "  ")) + "\n")
	}
	if r.Change != "" {
		// The change has lines of its own, which are indented so that none reads
		// as a line of the refusal, such as a fix.
		indented := "  " + strings.ReplaceAll(safeLines(strings.TrimSuffix(r.Change, "\n")), "\n", "\n  ")
		b.WriteString("change to commit:\n" + indented + "\n")
	}
	for _, command := range r.Fix {
		b.WriteString("fix: " + safe(command) + "\n")
	}
	return b.String()
}
