package testutil

import (
	"testing"
	"time"

	"github.com/onsi/gomega"
)

const (
	waitLimit    = 30 * time.Second
	waitInterval = 10 * time.Millisecond
)

// Wait calls check until it reports that the condition holds, and fails the
// test after 30 seconds (ENG-11). check also returns what it saw, such as the
// last lines of output, which the failure prints.
func Wait(t testing.TB, check func() (saw string, done bool)) {
	t.Helper()
	WaitWithin(t, waitLimit, check)
}

// WaitWithin is Wait with a limit of the caller's own.
func WaitWithin(t testing.TB, limit time.Duration, check func() (saw string, done bool)) {
	t.Helper()
	g := gomega.NewGomega(func(message string, _ ...int) {
		t.Helper()
		t.Fatal(message)
	})
	var saw string
	g.Eventually(func() bool {
		var done bool
		saw, done = check()
		return done
	}).WithTimeout(limit).WithPolling(waitInterval).Should(gomega.BeTrue(), func() string {
		return "last saw: " + saw
	})
}
