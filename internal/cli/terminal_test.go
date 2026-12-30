package cli

import (
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// atTerminal runs a command with standard output at a pseudo-terminal, and
// returns what the terminal receives.
func atTerminal(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	master, slave := openTerminal(t)
	read := make(chan string, 1)
	// The terminal holds little, so it is read while the command writes.
	go func() {
		// The read ends with an error when the other end is closed.
		content, _ := io.ReadAll(master)
		read <- string(content)
	}()
	var stderr strings.Builder
	code := Run(Process{Args: args, Stdout: slave, Stderr: &stderr, Dir: dir, Env: env})
	if err := slave.Close(); err != nil {
		t.Fatal(err)
	}
	if code != 0 || stderr.Len() > 0 {
		t.Errorf("ratchet %q = %d\n%s", args, code, stderr.String())
	}
	// A terminal ends a line with a carriage return and a line feed.
	return strings.ReplaceAll(<-read, "\r\n", "\n")
}

var (
	sgr     = regexp.MustCompile("\x1b\\[[0-9;]*m")
	padding = regexp.MustCompile(`(\S)  +`)
)

func TestATerminalChangesNoFact(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "AGC-12/4")

	root, _, _ := overview(t)
	for _, args := range [][]string{{"list"}, {"list", "--all"}, {"list", "014"}, {"log", "014"}} {
		piped := holds(t, root, nil, args...)
		colored := atTerminal(t, root, nil, args...)
		plain := atTerminal(t, root, []string{"NO_COLOR=yes"}, args...)
		if !sgr.MatchString(colored) {
			t.Errorf("%q has no color at a terminal:\n%q", args, colored)
		}
		if strings.Contains(plain, "\x1b") {
			t.Errorf("%q has color with NO_COLOR:\n%q", args, plain)
		}
		if got := sgr.ReplaceAllString(colored, ""); got != plain {
			t.Errorf("%q: color changes the text:\n%s\nwithout it:\n%s", args, got, plain)
		}
		if got, want := padding.ReplaceAllString(plain, "$1  "), padding.ReplaceAllString(piped, "$1  "); got != want {
			t.Errorf("%q at a terminal:\n%s\npiped:\n%s", args, got, want)
		}
	}
	// The columns line up at a terminal, and an empty NO_COLOR is not one.
	plain := atTerminal(t, root, []string{"NO_COLOR=1"}, "list")
	for _, want := range []string{
		"  P1  014-export.md    Export invoices as CSV  working  2/4  ",
		"  P2  015-refunds.md   Refund flow             ready    0/3\n",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("the columns do not line up with %q:\n%s", want, plain)
		}
	}
	if !sgr.MatchString(atTerminal(t, root, []string{"NO_COLOR="}, "list")) {
		t.Error("an empty NO_COLOR turned color off")
	}
}

// A column's width counts characters, not bytes.
func TestColumnsWithLettersOutsideASCII(t *testing.T) {
	t.Parallel()

	got := page{
		{
			table: "t",
			cells: []cell{{
				text: "éé",
			}, {
				text: "x",
			}},
		},
		{
			table: "t",
			cells: []cell{{
				text: "abc",
			}, {
				text: "y",
			}},
		},
		{
			table: "t",
			cells: []cell{{
				text: "a",
			}, {
				text: "z",
			}},
		},
	}.render(true, false)
	if want := "éé   x\nabc  y\na    z\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
