// Package term wraps golang.org/x/term, which tells a terminal from a pipe or a
// file (ENG-4).
package term

import "golang.org/x/term"

// IsTerminal reports whether a stream, such as a writer or a reader, is a
// terminal.
func IsTerminal(stream any) bool {
	file, ok := stream.(interface{ Fd() uintptr })
	return ok && term.IsTerminal(int(file.Fd()))
}
