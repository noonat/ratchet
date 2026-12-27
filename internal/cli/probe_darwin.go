// This file does not compile on macOS, to show that the check workflow fails.

package cli

var _ int = "a string"
