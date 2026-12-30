package testutil_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// fakeProgram returns a script that stands in for the real program a live test
// runs. It prints what it was given.
func fakeProgram(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile("testdata/fake_program.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestLiveCommandGivesOneProgramTheUsersFolders(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	u := newUser(t)
	real := filepath.Join(u.bin, "claude")
	testutil.WriteScript(t, real, fakeProgram(t))
	u.env["XDG_DATA_HOME"] = filepath.Join(u.home, "data")

	out := u.pass(t, "unchecked-live claude")
	for _, want := range []string{
		"args=an-argument\n",
		"HOME=" + u.home + "\n",
		"XDG_DATA_HOME=" + u.env["XDG_DATA_HOME"] + "\n",
		// The user had not set these, so the program gets none.
		"XDG_CONFIG_HOME=unset\n",
		"XDG_STATE_HOME=unset\n",
		"CLAUDE_CONFIG_DIR=unset\n",
		// Its own stub is off the path, and the others stay on it.
		"found=" + real + " " + u.tmp + "/",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the program did not print %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "other HOME="+u.tmp+"/") {
		t.Errorf("another child did not keep the temporary home folder:\n%s", out)
	}
}

func TestLiveCommandRefuses(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for program, want := range map[string]string{
		"sh":     `not "sh"`,
		"ollama": "ollama is not installed",
	} {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			u := newUser(t)
			// A path with nothing but go on it, so no ollama is installed.
			u.env["PATH"] = strings.Split(u.env["PATH"], string(os.PathListSeparator))[1]
			out, err := u.run(t, "unchecked-live "+program)
			if err == nil || !strings.Contains(out, want) {
				t.Errorf("the child did not fail with %q: %v\n%s", want, err, out)
			}
		})
	}
}

func TestLiveCommandNeedsTheLiveTag(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	withTag := filepath.Join(t.TempDir(), "live.test")
	build := exec.CommandContext(t.Context(), "go", "test", "-c", "-tags=live", "-o", withTag, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building with the live tag: %v\n%s", err, out)
	}
	tests := []struct {
		name   string
		binary string
		live   bool
	}{
		{
			name:   "this binary",
			binary: os.Args[0],
			live:   testutil.LiveBuild,
		},
		{
			name:   "a binary with the tag",
			binary: withTag,
			live:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			u := newUser(t)
			u.binary = tt.binary
			testutil.WriteScript(t, filepath.Join(u.bin, "claude"), fakeProgram(t))
			out, err := u.run(t, "live claude")
			ran := strings.Contains(out, "args=an-argument\n")
			if tt.live && (err != nil || !ran) {
				t.Errorf("the program did not run: %v\n%s", err, out)
			}
			if !tt.live && (err == nil || ran || !strings.Contains(out, "needs the build tag live")) {
				t.Errorf("the child did not refuse to run the program: %v\n%s", err, out)
			}
		})
	}
}
