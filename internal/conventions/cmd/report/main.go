// Command report reads the output of go test -json from a file. It prints the
// package results and the output of tests that did not pass. For a package that
// failed it also prints what a test that passed is credited with after its
// result, and a panic or fatal error whichever test it is credited to. It lists
// each test that took more than 1 second and did not call testutil.Slow
// (ENG-14). The list does not change the exit code.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/noonat/ratchet/internal/errors"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: report <go-test-json-file>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "report:", err)
		os.Exit(1)
	}
}

func run(path string, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.Wrap(err, "opening the test results")
	}
	defer func() { _ = f.Close() }()
	return report(f, out)
}
