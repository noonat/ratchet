package cli

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestARetiredCommandKeepsItsBehavior(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-1/4")
	dir := tree(t, map[string]string{"a.md": plain1("1")})
	for _, json := range []bool{true, false} {
		args := []string{"list", "--dir", "."}
		if json {
			args = append(args, "--json")
		}
		want := command(dir, args...)
		succeeded(t, want)
		in, err := parse(args)
		if err != nil {
			t.Fatal(err)
		}
		in.command.replacement = "ratchet plan list"
		var stdout, stderr strings.Builder
		p := Process{Args: args, Dir: dir, Stdout: &stdout, Stderr: &stderr}
		warnings, err := dispatch(t.Context(), p, in)
		got := finish(p, optionsOf(p), warnings, err)
		if got != want.code || stdout.String() != want.stdout || stderr.String() != "warning: ratchet list is retired. Use ratchet plan list\n" {
			t.Fatalf("exit %d\nstdout: %s\nstderr: %s", got, stdout.String(), stderr.String())
		}
	}
}
