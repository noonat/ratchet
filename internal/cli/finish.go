package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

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
		_, _ = fmt.Fprintf(p.Stderr, "warning: %s\n", o.describe(w))
	}
	if err == nil {
		return 0
	}

	// A refusal that was wrapped is printed without the added context. It is
	// not an error in the sense of ENG-6: its own message says what stopped the
	// command (AGC-10), and the JSON object has no field for a chain of
	// contexts, so the text does not have one either.
	var refusal *api.Refusal
	if !errors.As(err, &refusal) {
		// AGC-10 has no code for this, so there is no JSON for it either.
		_, _ = fmt.Fprintf(p.Stderr, "ratchet: %s\n", o.describe(err))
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
	encoder := json.NewEncoder(p.Stdout)
	// A fix such as -m <reason> is read by people too.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(api.ErrorDocument{Error: refusal}); err != nil {
		_, _ = fmt.Fprintf(p.Stderr, "ratchet: %s\n", o.describe(errors.Wrap(err, "writing the output")))
	}
	return code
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
	if r.Path != "" {
		b.WriteString(r.Path + ":")
		if r.Line != 0 {
			b.WriteString(strconv.Itoa(r.Line) + ":")
		}
		b.WriteString(" ")
	}
	b.WriteString(r.Message + "\n")
	for _, item := range r.Items {
		fields := slices.DeleteFunc([]string{item.ID, item.Title, item.Path}, func(s string) bool { return s == "" })
		if item.Count != nil {
			fields = append(fields, "("+strconv.Itoa(*item.Count)+")")
		}
		b.WriteString("  " + strings.Join(fields, "  ") + "\n")
	}
	if r.Change != "" {
		b.WriteString("change to commit:\n" + strings.TrimSuffix(r.Change, "\n") + "\n")
	}
	for _, command := range r.Fix {
		b.WriteString("fix: " + command + "\n")
	}
	return b.String()
}
