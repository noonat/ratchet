package conventions_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// hostile are flags that would each stop a check from failing.
const hostile = "-short -tags=live -run=Nothing -skip=. -list=. -n -c -exec=true"

// The fixture's only fault that an ordinary run sees is in a slow test, and its
// live test must not run.
var flagFixture = map[string]string{
	"fix/slow_test.go": `package fix

import (
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestSlow(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	t.Error("the slow test ran")
}
`,
	"fix/live_test.go": `//go:build live

package fix

import "testing"

func TestLiveClaude(t *testing.T) {
	t.Parallel()
	t.Error("the live test ran")
}
`,
}

func requireTestFailure(t *testing.T, dir string, env ...string) {
	t.Helper()
	out, err := makeTargetIn(t, dir, env, "test")
	if err == nil || !strings.Contains(out, "the slow test ran") || strings.Contains(out, "the live test ran") {
		t.Errorf("make test with %v: %v\n%s", env, err, out)
	}
}

func TestGoFlagsOfTheEnvironmentDoNotChangeWhatRuns(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, flagFixture)
	requireTestFailure(t, dir, "GOFLAGS=-buildvcs=false "+hostile)

	// go env -w writes this file, and the go command reads it when GOFLAGS is
	// empty.
	goenv := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(goenv, []byte("GOFLAGS="+hostile+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireTestFailure(t, dir, "GOENV="+goenv, "GOFLAGS=")
}

func TestGoFlagsDoNotChangeWhatIsLintedAndVetted(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := fixture(t, map[string]string{"fix/fix.go": `// Package fix is a fixture.
package fix

import "fmt"

// Print formats a string as a number, which vet reports.
func Print() string { return fmt.Sprintf("%d", "x") }
`})
	for target, flags := range map[string]string{"lint": "-n", "vet": "-printf=false"} {
		out, err := makeTargetIn(t, dir, []string{"GOFLAGS=-buildvcs=false " + flags}, target)
		if err == nil || !strings.Contains(out, "%d") {
			t.Errorf("make %s with %s: %v\n%s", target, flags, err, out)
		}
	}
}
