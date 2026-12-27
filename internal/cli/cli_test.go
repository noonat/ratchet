package cli

import (
	"runtime/debug"
	"strings"
	"syscall"
	"testing"
)

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		args           []string
		code           int
		stdout, stderr string
	}{
		{name: "version", args: []string{"--version"}, stdout: "ratchet " + version() + "\n"},
		{name: "no arguments", code: 2, stderr: "usage: ratchet --version\n"},
		{name: "unknown", args: []string{"plan"}, code: 2, stderr: "usage: ratchet --version\n"},
		{name: "extra argument", args: []string{"--version", "x"}, code: 2, stderr: "usage: ratchet --version\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			code := Run(Process{Args: tt.args, Stdout: &stdout, Stderr: &stderr})
			if code != tt.code || stdout.String() != tt.stdout || stderr.String() != tt.stderr {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q", tt.args, code, stdout.String(), stderr.String())
			}
		})
	}
}

// fullDisk fails every write, as /dev/full does.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

func TestRunFailsWhenTheOutputCannotBeWritten(t *testing.T) {
	t.Parallel()

	var stderr strings.Builder
	code := Run(Process{Args: []string{"--version"}, Stdout: fullDisk{}, Stderr: &stderr})
	want := "ratchet: writing the output: " + syscall.ENOSPC.Error() + "\n"
	if code != 1 || stderr.String() != want {
		t.Errorf("Run = %d, stderr %q, want 1 and %q", code, stderr.String(), want)
	}
}

func TestVersionOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{name: "no build information", want: "(devel)"},
		{name: "empty version", info: &debug.BuildInfo{}, ok: true, want: "(devel)"},
		{name: "version", info: &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, ok: true, want: "v1.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := versionOf(tt.info, tt.ok); got != tt.want {
				t.Errorf("versionOf = %q, want %q", got, tt.want)
			}
		})
	}
}
