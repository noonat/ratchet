package testutil_test

import (
	"slices"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// Not parallel: t.Setenv changes the process's environment.
func TestMakeEnvDropsWhatAnOuterMakePassesDown(t *testing.T) {
	dropped := []string{"MAKEFLAGS", "MFLAGS", "MAKELEVEL", "ONLY", "LIVE"}
	for _, name := range dropped {
		t.Setenv(name, "outer")
	}
	t.Setenv("KEPT", "outer")

	env := testutil.MakeEnv("LIVE=asked")
	for _, name := range dropped {
		if slices.Contains(env, name+"=outer") {
			t.Errorf("%s was kept", name)
		}
	}
	if !slices.Contains(env, "KEPT=outer") || !slices.Contains(env, "LIVE=asked") {
		t.Errorf("environment %q", env)
	}
}
