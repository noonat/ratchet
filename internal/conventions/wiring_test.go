package conventions_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// fakeGo returns a script that stands in for the go command. It records its
// arguments, and fails when it is the call that FAKE_FAIL numbers. WriteScript
// runs it once with no log.
func fakeGo(t *testing.T) string {
	t.Helper()
	return fixtureFiles(t, "fake_go")["go"]
}

// commands are what make check asks of go, in order, with the name of each
// results file cut off.
func commands() []string {
	const lintPrefix = "go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 "
	return []string{
		lintPrefix + "fmt --diff",
		lintPrefix + "run ./...",
		lintPrefix + "run --build-tags=live ./...",
		"go vet ./...",
		"go vet -tags=live ./...",
		"GOOS=darwin go build -o /dev/null ./...",
		"GOOS=darwin go vet ./...",
		"GOOS=darwin go vet -tags=live ./...",
		"go run ./internal/conventions/cmd/accept names",
		"go run ./internal/conventions/cmd/accept hash",
		"go test -race -count=1 -short=false -run= -skip= -list= -tags= -json ./...",
		"go run ./internal/conventions/cmd/report .build/check",
	}
}

var resultsName = regexp.MustCompile(`(\.build/check)\.[[:alnum:]]+`)

// The other tests show that each target fails on its fault. This one shows that
// make check runs every command of every target, in order, and fails with each.
// A fake go makes a whole run take milliseconds.
func TestCheckRunsEveryCommandAndFailsWithEach(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-12/1")
	testutil.Covers(t, "ENG-14/3")
	testutil.Covers(t, "ENG-19/3")

	dir := bare(t, nil)
	bin := t.TempDir()
	testutil.WriteScript(t, filepath.Join(bin, "go"), fakeGo(t))
	path := "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")

	want := commands()
	// Call 0 is none, so the first run passes.
	for fail := range len(want) + 1 {
		log := filepath.Join(t.TempDir(), "log")
		out, err := makeTargetIn(t, dir, []string{path, "FAKE_LOG=" + log, "FAKE_FAIL=" + strconv.Itoa(fail)}, "check")
		if (err != nil) != (fail > 0) || !strings.Contains(out, "make check took ") {
			t.Errorf("make check with failing call %d: %v\n%s", fail, err, out)
		}
		content, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSpace(resultsName.ReplaceAllString(string(content), "$1")), "\n")

		ran := want
		switch {
		// The results of failed tests are still reported.
		case fail > 0 && want[fail-1] == want[len(want)-2]:
		case fail > 0:
			ran = want[:fail]
		}
		if !slices.Equal(got, ran) {
			t.Errorf("with failing call %d, make check ran:\n%s\nwant:\n%s", fail, strings.Join(got, "\n"), strings.Join(ran, "\n"))
		}
	}
}

// The guard is read before any recipe, so a fixture with only the Makefile is
// enough.
func TestMakeRefusesFlagsThatWouldPassAFault(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := bare(t, nil)
	bin := t.TempDir()
	testutil.WriteScript(t, filepath.Join(bin, "go"), fakeGo(t))
	path := "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")
	run := func(env string, args ...string) (string, error) {
		log := "FAKE_LOG=" + filepath.Join(t.TempDir(), "log")
		return makeTargetIn(t, dir, []string{path, log, env}, args...)
	}
	const refusal = "make runs no check with -i, -n or -t"

	for _, args := range [][]string{
		{"-i", "check"},
		{"-n", "check"},
		{"-t", "check"},
		{"-kn", "check"},
		{"--ignore-errors", "test"},
		{"--dry-run", "lint"},
		{"--touch", "names"},
		{"-s", "-j4", "-i", "accept"},
		{"-n", "install", "check"},
		{"-n", "check-live", "LIVE=claude"},
		// make 3 writes the long option before the letter.
		{"-n", "--no-print-directory", "check"},
		{"-i", "--warn-undefined-variables", "check"},
	} {
		if out, err := run("MAKEFLAGS=", args...); err == nil || !strings.Contains(out, refusal) {
			t.Errorf("make %v: %v\n%s", args, err, out)
		}
	}
	for _, env := range []string{"MAKEFLAGS=i", "MAKEFLAGS=-n", "MAKEFLAGS=t", "MAKEFLAGS=--ignore-errors", "MAKEFLAGS=ks --no-print-directory -i"} {
		if out, err := run(env, "check"); err == nil || !strings.Contains(out, refusal) {
			t.Errorf("make check with %s: %v\n%s", env, err, out)
		}
	}

	// MAKEFLAGS as each make lays it out, after the guard's dash. Those of 3.81
	// are what 3.81 prints for the flags named, and this make cannot produce
	// them, so the guard's function is called with them.
	write(t, dir, "layout.mk", "include Makefile\n$(info letters=[$(call flag_letters,$(V),$(F))])\nlayout:;\n")
	for _, c := range []struct {
		version string
		flags   string
		letters string
	}{
		{
			version: "3.81",
			flags:   "-n",
			letters: "n",
		},
		{
			version: "3.81",
			flags:   "- --no-print-directory -n",
			letters: "n",
		},
		{
			version: "3.81",
			flags:   "- --warn-undefined-variables -i",
			letters: "i",
		},
		{
			version: "3.81",
			flags:   "- --no-print-directory -tk",
			letters: "t",
		},
		{
			version: "3.81",
			flags:   "-ikn",
			letters: "i n",
		},
		{
			version: "3.81",
			flags:   "- --no-print-directory",
			letters: "",
		},
		{
			version: "3.81",
			flags:   "-sk",
			letters: "",
		},
		// With -e, 3.81 reads the environment's value as it is.
		{
			version: "3.81",
			flags:   "-w -- ONLY=int",
			letters: "",
		},
		{
			version: "3.81",
			flags:   "-",
			letters: "",
		},
		{
			version: "3.82",
			flags:   "- --no-print-directory -n",
			letters: "n",
		},
		{
			version: "4.0",
			flags:   "-kn -Iinclude",
			letters: "n",
		},
		{
			version: "4.4.1",
			flags:   "-t -I/tmp",
			letters: "t",
		},
		{
			version: "4.4.1",
			flags:   "- -I/tmp/int",
			letters: "",
		},
		{
			version: "4.4.1",
			flags:   "- -l2 --no-print-directory",
			letters: "",
		},
		{
			version: "4.4.1",
			flags:   "- --no-print-directory",
			letters: "",
		},
		{
			version: "4.4.1",
			flags:   "- -- ONLY=int",
			letters: "",
		},
		{
			version: "4.4.1",
			flags:   "-s -Onone",
			letters: "",
		},
	} {
		out, err := run("MAKEFLAGS=", "-f", "layout.mk", "layout", "V="+c.version, "F="+c.flags)
		if want := "letters=[" + c.letters + "]"; err != nil || !strings.Contains(out, want) {
			t.Errorf("make %s with %q: want %s: %v\n%s", c.version, c.flags, want, err, out)
		}
	}

	// None of these is one of the three, though most hold their letters.
	for _, args := range [][]string{
		{"check"},
		{"--no-print-directory", "check"},
		{"--warn-undefined-variables", "check"},
		{"-I", "internal", "check"},
		{"-Iinternal", "check"},
		{"-j4", "check"},
		{"-k", "-s", "check"},
		{"check", "ONLY=int", "LIVE=podman"},
		{"--no-print-directory", "check", "ONLY=-n"},
		{"check", "NOTE=a -i"},
		{"-n"},
		{"-n", "install"},
	} {
		if out, err := run("MAKEFLAGS=", args...); err != nil || strings.Contains(out, refusal) {
			t.Errorf("make %v: %v\n%s", args, err, out)
		}
	}
}
