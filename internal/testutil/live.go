package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// LiveCommand returns a command that runs the real program, for a live test
// (ENG-19). It fails the test in a binary built without the live tag, because
// the real program can spend money and change the user's files.
//
// The test starts no other process with the user's own folders. The program
// passes them on to the processes that it starts itself. A live test copies no
// credential.
//
// HOME alone is not enough. With the other folder variables still pointing at
// temporary folders, podman listed no local image, because its storage is under
// XDG_DATA_HOME, and Claude Code answered that it was not logged in, because
// CLAUDE_CONFIG_DIR comes before HOME. So each of those variables gets the value
// the test process inherited, or is unset. The rest of the test's setup stays:
// the git configuration, and the stubs for the other programs.
func LiveCommand(t testing.TB, program string, args ...string) *exec.Cmd {
	t.Helper()
	if !liveBuild {
		t.Fatalf("a test that runs the real %s needs the build tag live, and runs in make check-live", program)
	}
	return liveCommand(t, program, args...)
}

func liveCommand(t testing.TB, program string, args ...string) *exec.Cmd {
	t.Helper()
	if original.stubs == "" {
		t.Fatal("LiveCommand needs testutil.Main")
	}
	if !slices.Contains(stubbed, program) {
		t.Fatalf("LiveCommand runs one of %s, not %q", strings.Join(stubbed, ", "), program)
	}

	stub := filepath.Join(original.stubs, program)
	path := slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(dir string) bool { return dir == stub })
	// exec.Command would search this process's path and find the stub.
	var binary string
	for _, dir := range path {
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			binary = candidate
			break
		}
	}
	if binary == "" {
		t.Fatalf("%s is not installed", program)
	}

	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return name == "PATH" || slices.ContainsFunc(userFolders, func(f struct {
			variable string
			name     string
		},
		) bool {
			return f.variable == name
		})
	})
	env = append(env, "PATH="+strings.Join(path, string(os.PathListSeparator)))
	for name, value := range original.folders {
		env = append(env, name+"="+value)
	}

	cmd := exec.CommandContext(t.Context(), binary, args...)
	cmd.Env = env
	return cmd
}
