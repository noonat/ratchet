// Package testutil holds the setup and helpers of Ratchet's tests.
package testutil

import "testing"

// Slow marks a test that takes more than 1 second on a quiet machine, or starts
// more than a few child processes (ENG-14). It is the first line of the test,
// and it skips the test under go test -short.
func Slow(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("slow test")
	}
	// make check looks for this line when it lists unmarked slow tests.
	t.Log("testutil.Slow: marked slow")
}

// Covers records that the test proves an acceptance criterion, written as the
// requirement's ID, a slash and the position in its list (ENG-19). The argument
// is a string literal, so that a check can read it from the source.
func Covers(t testing.TB, criterion string) {
	t.Helper()
	t.Log("testutil.Covers: " + criterion)
}
