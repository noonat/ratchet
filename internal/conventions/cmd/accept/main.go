// Command accept checks the acceptance criteria of the documents against the
// tests that claim them (ENG-19). It runs in the module's root folder, and the
// Makefile calls it:
//
//	accept names                 fail on a claim of a criterion that does not exist
//	accept hash                  print the first line of a results file
//	accept programs <program>    list what make check-live runs
//	accept check [-only <file>]  make accept
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/noonat/ratchet/internal/errors"
)

func main() {
	if err := run(".", os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "accept:", err)
		os.Exit(1)
	}
}

func run(tree string, args []string, w io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "names":
		_, err := readProject(tree)
		return err
	case len(args) == 1 && args[0] == "hash":
		line, err := sourceLine(tree)
		if err != nil {
			return err
		}
		return write(w, line)
	case len(args) == 2 && args[0] == "programs":
		list, err := livePrograms(args[1])
		if err != nil {
			return err
		}
		return write(w, list)
	case len(args) == 1 && args[0] == "check":
		return check(tree, nil, w)
	case len(args) == 3 && args[0] == "check" && args[1] == "-only":
		return check(tree, &args[2], w)
	}
	return errors.New("usage: accept names | hash | programs <program> | check [-only <file>]")
}

func write(w io.Writer, s string) error {
	_, err := io.WriteString(w, s)
	return errors.Wrap(err, "writing the output")
}
