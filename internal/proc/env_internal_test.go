package proc

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestTheListHoldsEveryVariableGitNames(t *testing.T) {
	t.Parallel()

	out, err := exec.CommandContext(t.Context(), "git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatal(err)
	}
	listed := strings.Fields(string(out))
	// The floor fails a git that listed nothing (ENG-10).
	if len(listed) < 10 {
		t.Fatalf("git listed %q", listed)
	}
	// A git other than the installed one can list fewer, so proc's list may hold
	// more.
	for _, name := range listed {
		if !slices.Contains(gitRepositoryVariables, name) {
			t.Errorf("git lists %s, which proc does not remove", name)
		}
	}
}
