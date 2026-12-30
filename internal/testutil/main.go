package testutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stubbed are the programs whose real versions cost money, change files outside
// a test or reach a service: the executors and Eyeball.
var stubbed = []string{"claude", "podman", "ollama", "eyeball"}

// userFolders are the variables that Main points at temporary folders, each with
// the folder's name under the temporary root.
var userFolders = []struct {
	variable string
	name     string
}{
	{variable: "HOME", name: "home"},
	{variable: "XDG_CONFIG_HOME", name: "config"},
	{variable: "XDG_STATE_HOME", name: "state"},
	{variable: "XDG_DATA_HOME", name: "data"},
	{variable: "CLAUDE_CONFIG_DIR", name: "claude"},
}

// inherited is what the test process was started with, which a live test and
// the check of the user's folders need after Main has changed the environment.
type inherited struct {
	// folders holds the userFolders variables that were set.
	folders map[string]string
	// stubs is the folder that holds one folder for each stub. It is empty until
	// Main has run.
	stubs string
	// templates is the folder that Template builds in, set as stubs is.
	templates string
}

var original inherited

// Main sets up a test package so that its tests do not find the user's folders,
// git configuration, executors or gate slots (ENG-8), runs the tests and exits.
// Every test package calls it from TestMain. The go command still uses the
// user's own build cache and module folder.
//
// The package fails when a test ran one of the stubs, when Main cannot remove
// its temporary folder, or when Ratchet's folders or Claude Code's settings or
// plugin list under the user's real folders changed while the tests ran. The
// lock files of gates and runs do not count. Other changes that the user makes
// at the same time do.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) (code int) {
	root, err := os.MkdirTemp("", "ratchet-test-*")
	if err != nil {
		return fail(err)
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			code = fail(err)
		}
	}()

	original = inherited{folders: map[string]string{}}
	for _, f := range userFolders {
		if v, ok := os.LookupEnv(f.variable); ok {
			original.folders[f.variable] = v
		}
	}
	paths := watchedPaths(original.folders)
	before := snapshot(paths)

	calls := filepath.Join(root, "stub-calls")
	if err := setUp(root, calls); err != nil {
		return fail(err)
	}

	code = m.Run()

	if called, err := os.ReadFile(calls); err == nil {
		code = fail(fmt.Errorf("a test ran a stub. A test that needs one of %s installs a stub of its own. Calls:\n%s",
			strings.Join(stubbed, ", "), called))
	} else if !os.IsNotExist(err) {
		code = fail(err)
	}
	if changed := differences(before, snapshot(paths)); len(changed) > 0 {
		code = fail(fmt.Errorf("the user's own files changed while the tests ran:\n%s",
			strings.Join(changed, "\n")))
	}
	return code
}

// fail prints the error and returns the exit code of a failed package.
func fail(err error) int {
	_, _ = fmt.Fprintln(os.Stderr, "testutil:", err)
	return 1
}

// setUp changes the process's environment, which every test and every process a
// test starts inherits.
func setUp(root, calls string) error {
	// The go command finds its caches and module folder through HOME, so they
	// are read before HOME moves. A test that runs go would otherwise download
	// and compile everything again.
	out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	if err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	goPaths := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(goPaths) != 3 {
		return fmt.Errorf("go env printed %q, want three paths", out)
	}

	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		if strings.HasPrefix(name, "RATCHET_") || strings.HasPrefix(name, "GIT_") {
			if err := os.Unsetenv(name); err != nil {
				return err
			}
		}
	}

	env := map[string]string{
		"GOCACHE":    goPaths[0],
		"GOMODCACHE": goPaths[1],
		"GOPATH":     goPaths[2],
		// go install writes to GOBIN, or to GOPATH/bin, both in the user's own
		// folders.
		"GOBIN":               filepath.Join(root, "gobin"),
		"RATCHET_GATE_SLOTS":  "0",
		"GORACE":              "atexit_sleep_ms=0",
		"GIT_CONFIG_GLOBAL":   filepath.Join(root, "gitconfig"),
		"GIT_CONFIG_NOSYSTEM": "1",
	}
	for _, f := range userFolders {
		dir := filepath.Join(root, f.name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
		env[f.variable] = dir
	}
	if err := TurnTelemetryOff(env["HOME"], env["XDG_CONFIG_HOME"]); err != nil {
		return err
	}

	// Without a name and email, each commit looks up the host's name. Hooks and
	// background maintenance would run programs inside a test's repository.
	const gitconfig = `[user]
	name = Ratchet Test
	email = test@example.invalid
[core]
	hooksPath = ` + os.DevNull + `
[maintenance]
	auto = false
[gc]
	auto = 0
[init]
	defaultBranch = main
`
	if err := os.WriteFile(env["GIT_CONFIG_GLOBAL"], []byte(gitconfig), 0o600); err != nil {
		return err
	}

	original.templates = filepath.Join(root, "templates")
	if err := os.Mkdir(original.templates, 0o700); err != nil {
		return err
	}

	path, err := writeStubs(filepath.Join(root, "stubs"), calls)
	if err != nil {
		return err
	}
	env["PATH"] = path + string(os.PathListSeparator) + os.Getenv("PATH")

	for name, value := range env {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}

// TurnTelemetryOff turns Go's telemetry off for a home folder that a test made,
// and for its XDG_CONFIG_HOME when config is not empty. Call it before a go
// command runs with that folder.
//
// With no mode file, the go command starts a detached process that writes under
// the configuration folder and can still be writing after the command returns.
// Removing a test's temporary folder then failed with "directory not empty".
func TurnTelemetryOff(home, config string) error {
	// The go command reads the first of these on Linux and the second on macOS,
	// which ignores XDG_CONFIG_HOME.
	folders := []string{filepath.Join(home, ".config"), filepath.Join(home, "Library", "Application Support")}
	if config != "" {
		folders = append(folders, config)
	}
	for _, folder := range folders {
		dir := filepath.Join(folder, "go", "telemetry")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "mode"), []byte("off\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// writeStubs writes a failing stub for each of stubbed, each in its own folder
// so that a live test can drop one, and returns those folders as a path list.
func writeStubs(dir, calls string) (string, error) {
	original.stubs = dir
	var folders []string
	for _, name := range stubbed {
		folder := filepath.Join(dir, name)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return "", err
		}
		// The call is recorded because a test can ignore the exit code.
		script := fmt.Sprintf(`#!/bin/sh
echo "%[1]s $*" >>'%[2]s'
echo "testutil: a test ran the stub for %[1]s" >&2
exit 97
`, name, calls)
		if err := writeScript(filepath.Join(folder, name), script); err != nil {
			return "", err
		}
		folders = append(folders, folder)
	}
	// Writing a script runs it once, which recorded a call for each stub.
	if err := os.Remove(calls); err != nil {
		return "", err
	}
	return strings.Join(folders, string(os.PathListSeparator)), nil
}
