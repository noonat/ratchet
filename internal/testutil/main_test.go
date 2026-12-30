package testutil_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.Main(m)
}

// helperVariable selects what TestHelperProcess does. Main clears RATCHET_ and
// GIT_ variables, so it starts with neither.
const helperVariable = "TESTUTIL_HELPER"

// user is a made-up user's folders and path, from which a child of the test
// binary starts. The child's Main treats them as the real ones, so no test
// touches the real ones.
type user struct {
	home string
	tmp  string
	bin  string
	env  map[string]string
	// binary is the test binary to start.
	binary string
}

func newUser(t *testing.T) *user {
	t.Helper()
	root := t.TempDir()
	u := &user{
		home: filepath.Join(root, "home"),
		tmp:  filepath.Join(root, "tmp"),
		bin:  filepath.Join(root, "bin"),

		binary: os.Args[0],
	}
	for _, dir := range []string{u.home, u.tmp, u.bin} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	u.env = map[string]string{
		"HOME":   u.home,
		"TMPDIR": u.tmp,
		"PATH": strings.Join([]string{u.bin, filepath.Dir(goBinary), "/usr/bin", "/bin"},
			string(os.PathListSeparator)),
		"GOCACHE":    os.Getenv("GOCACHE"),
		"GOMODCACHE": os.Getenv("GOMODCACHE"),
		"GOPATH":     os.Getenv("GOPATH"),
		"GORACE":     os.Getenv("GORACE"),
	}
	return u
}

func (u *user) file(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(u.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// run starts the test binary as this user, with TestHelperProcess doing what
// mode says, and checks that Main removed its temporary folder.
func (u *user) run(t *testing.T, mode string) (string, error) {
	t.Helper()
	out, err := u.start(t, mode)
	if left, readErr := os.ReadDir(u.tmp); readErr != nil || len(left) > 0 {
		t.Errorf("the child left %v in its temporary folder: %v", left, readErr)
	}
	return out, err
}

func (u *user) start(t *testing.T, mode string) (string, error) {
	t.Helper()
	// The child's Main runs go with this user's folders.
	if err := testutil.TurnTelemetryOff(u.home, u.env["XDG_CONFIG_HOME"]); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), u.binary, "-test.run=^TestHelperProcess$", "-test.v")
	cmd.Env = []string{helperVariable + "=" + mode}
	for name, value := range u.env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (u *user) pass(t *testing.T, mode string) string {
	t.Helper()
	out, err := u.run(t, mode)
	if err != nil {
		t.Fatalf("the child failed: %v\n%s", err, out)
	}
	return out
}

func TestHelperProcess(t *testing.T) {
	t.Parallel()
	mode := os.Getenv(helperVariable)
	verb, arg, _ := strings.Cut(mode, " ")
	switch verb {
	case "":
		t.Skip("run by the other tests of this package")
	case "env":
		for _, v := range os.Environ() {
			fmt.Println("env " + v)
		}
		repo := t.TempDir()
		for _, args := range [][]string{
			{"init", "-q"},
			{"commit", "-q", "--allow-empty", "-m", "one"},
			{"log", "--format=commit by %an <%ae>, %cn <%ce>"},
			{"config", "--get", "core.hooksPath"},
			{"config", "--get", "maintenance.auto"},
			{"config", "--get", "gc.auto"},
			{"config", "--list", "--show-scope"},
		} {
			out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			fmt.Printf("git %s: %s", args[len(args)-1], out)
		}
	case "stub":
		// The test passes on an error, as code under test might drop one.
		err := exec.CommandContext(t.Context(), arg, "--a-flag").Run()
		fmt.Println("the stub returned", err)
	case "write":
		if err := os.MkdirAll(filepath.Dir(arg), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(arg, []byte("written by a test"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "remove":
		if err := os.Remove(arg); err != nil {
			t.Fatal(err)
		}
	case "stuck":
		// A folder that cannot be written to keeps what is in it.
		dir := filepath.Join(os.Getenv("HOME"), "stuck")
		if err := os.MkdirAll(filepath.Join(dir, "file"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
	case "live", "unchecked-live":
		command := testutil.LiveCommand
		if verb == "unchecked-live" {
			command = testutil.UncheckedLiveCommand
		}
		out, err := command(t, arg, "an-argument").CombinedOutput()
		if err != nil {
			t.Fatalf("live %s: %v\n%s", arg, err, out)
		}
		fmt.Print(string(out))
		// Another child keeps the test's own folders.
		other, err := exec.CommandContext(t.Context(), "sh", "-c", `echo "other HOME=$HOME"`).Output()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Print(string(other))
	default:
		t.Fatalf("unknown mode %q", mode)
	}
}

// values returns the variables that the "env" child printed.
func values(out string) map[string]string {
	env := map[string]string{}
	for line := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "env "); ok {
			name, value, _ := strings.Cut(v, "=")
			env[name] = value
		}
	}
	return env
}

func TestMainSetsUpThePackage(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	u := newUser(t)
	// A hook that fails every commit, a repository that does not exist, and
	// what a gate sets for its commands.
	hooks := filepath.Dir(u.file(t, "hooks/pre-commit", "#!/bin/sh\nexit 1\n"))
	if err := os.Chmod(filepath.Join(hooks, "pre-commit"), 0o700); err != nil {
		t.Fatal(err)
	}
	u.file(t, ".gitconfig", "[core]\n\thooksPath = "+hooks+"\n[user]\n\tname = The User\n")
	u.env["XDG_CONFIG_HOME"] = filepath.Join(u.home, "config")
	u.env["GIT_DIR"] = filepath.Join(u.home, "no-such-repository")
	u.env["GIT_AUTHOR_NAME"] = "The User"
	u.env["RATCHET_GATE_SLOT"] = "1"
	u.env["RATCHET_GATE_SLOTS"] = "2"
	u.env["RATCHET_BY"] = "agent"
	u.env["GORACE"] = "halt_on_error=1"
	u.env["GOBIN"] = filepath.Join(u.home, "bin")

	// With none of these set, the go command finds them under this user's home
	// folder. The child inherits none, so it has them only if Main sets them.
	goPaths := []string{"GOCACHE", "GOMODCACHE", "GOPATH"}
	for _, name := range goPaths {
		delete(u.env, name)
	}
	if err := testutil.TurnTelemetryOff(u.home, u.env["XDG_CONFIG_HOME"]); err != nil {
		t.Fatal(err)
	}
	goEnv := exec.CommandContext(t.Context(), "go", append([]string{"env"}, goPaths...)...)
	for name, value := range u.env {
		goEnv.Env = append(goEnv.Env, name+"="+value)
	}
	printed, err := goEnv.Output()
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := strings.Fields(string(printed))
	if len(wantPaths) != len(goPaths) {
		t.Fatalf("go env printed %q, want three paths", printed)
	}

	out := u.pass(t, "env")
	env := values(out)

	folders := []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "GOBIN"}
	seen := map[string]bool{}
	for _, name := range folders {
		if dir := env[name]; !strings.HasPrefix(dir, u.tmp+"/") || seen[dir] {
			t.Errorf("%s=%q, want a temporary folder of its own", name, dir)
		} else {
			seen[dir] = true
		}
	}
	for name := range env {
		kept := []string{"RATCHET_GATE_SLOTS", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM"}
		// git sets no variable in the child's own environment.
		if (strings.HasPrefix(name, "RATCHET_") || strings.HasPrefix(name, "GIT_")) && !slices.Contains(kept, name) {
			t.Errorf("%s was not cleared", name)
		}
	}
	for name, want := range map[string]string{
		"RATCHET_GATE_SLOTS":  "0",
		"GORACE":              "atexit_sleep_ms=0",
		"GIT_CONFIG_NOSYSTEM": "1",
	} {
		if env[name] != want {
			t.Errorf("%s=%q, want %q", name, env[name], want)
		}
	}
	for i, name := range goPaths {
		if want := wantPaths[i]; env[name] != want || !strings.HasPrefix(want, u.home+"/") {
			t.Errorf("%s=%q, want %q, under the home folder Main was started with", name, env[name], want)
		}
	}
	for _, want := range []string{
		"commit by Ratchet Test <test@example.invalid>, Ratchet Test <test@example.invalid>\n",
		"git core.hooksPath: /dev/null\n",
		"git maintenance.auto: false\n",
		"git gc.auto: 0\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the child did not print %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "system\t") {
		t.Errorf("git read the system configuration:\n%s", out)
	}
}

// The mark that a gate sets would otherwise make a gate in a test skip its slot,
// and the limit would make it take one of the machine's.
func TestMainClearsTheGateSlot(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-10/5")

	u := newUser(t)
	u.env["RATCHET_GATE_SLOT"] = "1"
	env := values(u.pass(t, "env"))
	if slot, ok := env["RATCHET_GATE_SLOT"]; ok || env["RATCHET_GATE_SLOTS"] != "0" {
		t.Errorf("RATCHET_GATE_SLOT=%q, RATCHET_GATE_SLOTS=%q, want unset and 0", slot, env["RATCHET_GATE_SLOTS"])
	}
}

func TestAFolderThatCannotBeRemovedFailsThePackage(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can remove what is in any folder")
	}

	u := newUser(t)
	out, err := u.start(t, "stuck")
	stuck, globErr := filepath.Glob(filepath.Join(u.tmp, "ratchet-test-*", "home", "stuck"))
	if globErr != nil || len(stuck) != 1 {
		t.Fatalf("the child left %v, %v, want one folder\n%s", stuck, globErr, out)
	}
	// This test's own folder is removed next.
	if err := os.Chmod(stuck[0], 0o700); err != nil {
		t.Fatal(err)
	}
	if err == nil || !strings.Contains(out, "\ntestutil: ") || !strings.Contains(out, "permission denied") {
		t.Errorf("the child did not fail and say why: %v\n%s", err, out)
	}
}

func TestMainTurnsTelemetryOff(t *testing.T) {
	t.Parallel()

	// A child can unset XDG_CONFIG_HOME, and then the go command reads the
	// configuration folder under HOME.
	for _, unset := range []string{"", "XDG_CONFIG_HOME="} {
		cmd := exec.CommandContext(t.Context(), "go", "env", "GOTELEMETRY")
		cmd.Env = append(os.Environ(), unset)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != "off\n" {
			t.Errorf("with %q, telemetry is %q, want off", unset, out)
		}
	}
}

func TestPathFindsEachStub(t *testing.T) {
	t.Parallel()

	for _, program := range []string{"claude", "podman", "ollama", "eyeball"} {
		path, err := exec.LookPath(program)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), "testutil: a test ran the stub for "+program) {
			t.Errorf("the path finds %s, which is not the stub", path)
		}
	}
}

func TestRunningAStubFailsThePackage(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-8/1")

	for _, program := range []string{"claude", "podman", "ollama", "eyeball"} {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			u := newUser(t)
			out, err := u.run(t, "stub "+program)
			if err == nil || !strings.Contains(out, program+" --a-flag\n") {
				t.Errorf("the child did not fail and name the call: %v\n%s", err, out)
			}
			if !strings.Contains(out, "the stub returned exit status 97\n") {
				t.Errorf("the stub did not fail:\n%s", out)
			}
		})
	}
}
