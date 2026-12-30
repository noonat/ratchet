package main

import (
	"bufio"
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.Main(m)
}

// output runs a command in the module's root folder, which is this package's,
// and returns its standard output.
func output(t *testing.T, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Env = env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return string(out)
}

// The subtests run one binary, built with no flags.
func TestTheBuiltBinary(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	binary := filepath.Join(t.TempDir(), "ratchet")
	output(t, nil, "go", "build", "-o", binary, ".")

	t.Run("version", func(t *testing.T) {
		t.Parallel()
		testutil.Covers(t, "AGC-16/1")

		info, err := buildinfo.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		if info.Main.Version == "" {
			t.Fatal("the build information has no version")
		}
		got := output(t, nil, binary, "--version")
		if want := "ratchet " + info.Main.Version + "\n"; got != want {
			t.Errorf("--version printed %q, want %q", got, want)
		}
	})

	t.Run("an interrupted close", func(t *testing.T) {
		t.Parallel()
		testutil.Covers(t, "ENG-2/3")

		interrupted(t, binary, syscall.SIGINT)
	})

	// main passes the environment and standard error on, and exits with the
	// code of the command line.
	t.Run("a failed write with RATCHET_DEBUG", func(t *testing.T) {
		t.Parallel()

		// A file opened for reading fails every write to it.
		readOnly, err := os.Open("go.mod")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = readOnly.Close() })
		code, stderr := failed(t, testutil.MakeEnv("RATCHET_DEBUG=1"), readOnly, binary, "--version")

		_, stack, _ := strings.Cut(stderr, "-- stack trace:\n  | ")
		if code != 1 || !strings.HasPrefix(stack, "github.com/noonat/ratchet/internal/cli.") {
			t.Errorf("exit %d, want 1 and a stack that starts in internal/cli:\n%s", code, stderr)
		}
	})

	// A listing starts no process and changes no file. A program started by its
	// name would be one of the stubs, and internal/conventions checks that the
	// packages of a view start none by its path either.
	t.Run("a listing starts nothing and writes nothing", func(t *testing.T) {
		t.Parallel()
		testutil.Covers(t, "STA-12/1")
		testutil.Covers(t, "ID-1/2")

		scratch := t.TempDir()
		marker := filepath.Join(scratch, "started")
		stubs := filepath.Join(scratch, "bin")
		if err := os.Mkdir(stubs, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"git", "sh", "bash", "make"} {
			testutil.WriteScript(t, filepath.Join(stubs, name), "#!/bin/sh\n: >>"+marker+"\n")
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		plans := filepath.Join(scratch, "plans")
		files := map[string]string{
			"a.md": "---\nratchet: 1\nplan: p-11111111\nrepos: [app]\ngates: [make]\n---\n\n## Step\n\n- [/] x\n",
			"b.md": "---\nratchet: 1\n---\n\n## Step\n\n- [ ] a plan with no ID\n",
		}
		then := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Mkdir(plans, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			path := filepath.Join(plans, name)
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, then, then); err != nil {
				t.Fatal(err)
			}
		}
		for _, args := range [][]string{{"list"}, {"list", "a"}, {"log", "a"}} {
			cmd := exec.CommandContext(t.Context(), binary, append(args, "--dir", plans)...)
			cmd.Env = testutil.MakeEnv("PATH=" + stubs)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%q: %v\n%s", args, err, out)
			}
		}
		if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
			t.Error("a process was started")
		}
		entries, err := os.ReadDir(plans)
		if err != nil || len(entries) != len(files) {
			t.Fatalf("the folder holds %d entries, %v", len(entries), err)
		}
		for name, content := range files {
			path := filepath.Join(plans, name)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != content || !info.ModTime().Equal(then) {
				t.Errorf("%s was changed", name)
			}
		}
	})

	// The gate's commands are in process groups of their own, which a signal to
	// Ratchet does not reach, so main has to cancel the gate on one.
	t.Run("a gate that is stopped", func(t *testing.T) {
		t.Parallel()
		testutil.Covers(t, "GATE-16/3")
		testutil.Covers(t, "STA-11/4")

		for _, sent := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
			t.Run(sent.String(), func(t *testing.T) {
				t.Parallel()
				stoppedGate(t, binary, sent)
			})
		}
	})

	// A gate's commands would outlive a Ratchet that the write ended, so it goes
	// on to record them, and only then ends by the signal.
	t.Run("a gate whose reader goes away", func(t *testing.T) {
		t.Parallel()

		for _, tt := range []struct {
			name   string
			stdout bool
			stderr bool
		}{
			{
				name:   "of both streams",
				stdout: true,
				stderr: true,
			},
			{
				name:   "of standard error",
				stderr: true,
			},
			{
				name:   "of standard output",
				stdout: true,
			},
		} {
			for _, command := range []string{"gate", "done", "ack"} {
				t.Run(command+" "+tt.name, func(t *testing.T) {
					t.Parallel()
					closedOutput(t, binary, command, tt.stdout, tt.stderr)
				})
			}
		}
	})

	t.Run("a gate with GIT_DIR set", func(t *testing.T) {
		t.Parallel()
		testutil.Covers(t, "ENG-17/4")
		gateUnderGitDir(t, binary)
	})

	// As head does, the reader of a pipe can stop before the output ends. The
	// signal that the write raises ends the process, on either stream.
	t.Run("a closed pipe", func(t *testing.T) {
		t.Parallel()

		for _, onStderr := range []bool{false, true} {
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := read.Close(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = write.Close() })
			var quiet bytes.Buffer
			cmd := exec.CommandContext(t.Context(), binary, "--help")
			cmd.Stdout, cmd.Stderr = write, &quiet
			if onStderr {
				// An unknown command writes only to standard error.
				cmd = exec.CommandContext(t.Context(), binary, "nope")
				cmd.Stdout, cmd.Stderr = &quiet, write
			}
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) {
				t.Fatal(err)
			}
			status, _ := exit.Sys().(syscall.WaitStatus)
			if !status.Signaled() || status.Signal() != syscall.SIGPIPE || quiet.Len() > 0 {
				t.Errorf("on standard error %t: got %v and %q", onStderr, exit, quiet.String())
			}
		}
	})

	// Git sets GIT_DIR for its hooks, where a check is likely to run, and it
	// names another repository than the one a logs folder is in.
	t.Run("a check in a hook asks the repository of the logs folder", func(t *testing.T) {
		t.Parallel()

		scratch, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		calls := filepath.Join(scratch, "calls")
		stubs := filepath.Join(scratch, "bin")
		app := filepath.Join(scratch, "app")
		for _, folder := range []string{stubs, filepath.Join(app, ".git")} {
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		testutil.WriteScript(t, filepath.Join(stubs, "git"),
			"#!/bin/sh\nprintf '%s|%s|%s\\n' \"${GIT_DIR-unset}\" \"${GIT_WORK_TREE-unset}\" \"$PWD\" >>"+calls+"\nexit 1\n")
		if err := os.Remove(calls); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		for name, content := range map[string]string{
			"ratchet.json":  `{"version": 1, "workspace": {"logs": "app/logs"}}`,
			"app/.git/HEAD": "ref: refs/heads/main\n",
		} {
			if err := os.WriteFile(filepath.Join(scratch, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), binary, "check")
		cmd.Dir = scratch
		cmd.Env = testutil.MakeEnv("PATH="+stubs+":/usr/bin:/bin", "GIT_DIR=/elsewhere/.git", "GIT_WORK_TREE=/elsewhere")
		out, err := cmd.Output()
		if code := cmd.ProcessState.ExitCode(); code != 1 || !strings.Contains(string(out), "logs-not-ignored") {
			t.Errorf("= %d, %v: %s", code, err, out)
		}
		got, err := os.ReadFile(calls)
		if err != nil || string(got) != "unset|unset|"+app+"\n" {
			t.Errorf("git was run with %q, %v", got, err)
		}
	})

	t.Run("an unknown command", func(t *testing.T) {
		t.Parallel()

		code, stderr := failed(t, nil, nil, binary, "lst")
		if code != 2 || !strings.Contains(stderr, `"lst"`) || !strings.Contains(stderr, "ratchet --help") {
			t.Errorf("exit %d, want 2 and a message that names lst and ratchet --help:\n%s", code, stderr)
		}
	})
}

// failed runs a command that is expected to fail, and returns its exit code and
// standard error. A nil stdout discards standard output.
func failed(t *testing.T, env []string, stdout *os.File, name string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Env = env
	if stdout != nil {
		cmd.Stdout = stdout
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		return exit.ExitCode(), stderr.String()
	} else if err != nil {
		t.Fatalf("%s %s: %v", name, strings.Join(args, " "), err)
	}
	return 0, stderr.String()
}

// A linked worktree and a build with no version control both give "(devel)",
// which a constant would satisfy. A tagged repository of its own gives a version
// that only the build information holds.
func TestVersionOfATaggedBuild(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "AGC-16/1")

	repo := t.TempDir()
	copySources(t, repo)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "one"}, {"tag", "v1.2.3"}} {
		output(t, nil, "git", append([]string{"-C", repo}, args...)...)
	}

	binary := filepath.Join(t.TempDir(), "ratchet")
	output(t, nil, "go", "-C", repo, "build", "-buildvcs=true", "-o", binary, ".")
	if got := output(t, nil, binary, "--version"); got != "ratchet v1.2.3\n" {
		t.Errorf("--version printed %q, want the tag v1.2.3", got)
	}
}

// copySources copies what go build reads into dir: go.mod, go.sum and every Go
// file that is not a test.
func copySources(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != "." && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		source := strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
		if !source && name != "go.mod" && name != "go.sum" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMakeInstallWritesOneBinaryToGOBIN(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-1/2")

	// The caches stay where they are, so that the install does not download
	// or compile everything again under the scratch folders.
	caches := strings.Fields(output(t, nil, "go", "env", "GOCACHE", "GOMODCACHE"))
	scratch := t.TempDir()
	gobin := filepath.Join(scratch, "gobin")
	// On macOS the go command reads its configuration from under this HOME.
	if err := testutil.TurnTelemetryOff(filepath.Join(scratch, "home"), ""); err != nil {
		t.Fatal(err)
	}
	env := testutil.MakeEnv(
		"HOME="+filepath.Join(scratch, "home"),
		"GOPATH="+filepath.Join(scratch, "gopath"),
		"GOBIN="+gobin,
		"GOCACHE="+caches[0],
		"GOMODCACHE="+caches[1],
	)

	if got := output(t, env, "make", "-n", "install"); got != "go install .\n" {
		t.Errorf("make install runs %q, want go install and nothing else", got)
	}
	// A ratchet binary may be in the root folder already, from go build.
	before, beforeErr := os.Stat("ratchet")
	output(t, env, "make", "install")
	after, afterErr := os.Stat("ratchet")

	var installed []string
	err := filepath.WalkDir(scratch, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(path, gobin+string(filepath.Separator)) || d.Name() == "ratchet" {
			installed = append(installed, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(gobin, "ratchet")}; !slices.Equal(installed, want) {
		t.Errorf("installed %v, want %v", installed, want)
	}
	if afterErr == nil && (beforeErr != nil || !after.ModTime().Equal(before.ModTime())) {
		t.Error("make install wrote a binary in the module's root folder")
	}
}

// gatedWorkspace is a workspace with one plan of one step, whose gate's
// commands are given as the JSON strings of the plan's "gates" list. The files
// are written below the workspace, and the repository app is its folder app.
func gatedWorkspace(t *testing.T, gates string, files map[string]string) (workspace string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace = filepath.Join(root, "w")
	all := map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}, "logs": "logs"}}`,
		"plans/a.md": "---\nratchet: 1\nplan: p-11111111\nrepos: [app]\ngates: [" + gates + "]\n---\n\n" +
			"## Step\n\n- [/] x\n",
		"app/file": "",
	}
	maps.Copy(all, files)
	for name, content := range all {
		path := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return workspace
}

// theStep returns the ID of the workspace's one step.
func theStep(t *testing.T, binary, workspace string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binary, "list", "a", "--json")
	cmd.Dir, cmd.Env = workspace, testutil.MakeEnv()
	listed, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var detail struct {
		Steps []struct {
			ID string `json:"id"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(listed, &detail); err != nil || len(detail.Steps) != 1 {
		t.Fatal(err, string(listed))
	}
	return detail.Steps[0].ID
}

// commandGroup reads the process group that a gate command wrote to the
// workspace's file "group", and kills it when the test ends, so that a command
// that was left running does not outlive the test.
func commandGroup(t *testing.T, workspace string) int {
	t.Helper()
	var group int
	testutil.Wait(t, func() (string, bool) {
		said, err := os.ReadFile(filepath.Join(workspace, "group"))
		if err != nil {
			return err.Error(), false
		}
		group, err = strconv.Atoi(strings.TrimSpace(string(said)))
		return string(said), err == nil && strings.HasSuffix(string(said), "\n")
	})
	t.Cleanup(func() { _ = syscall.Kill(-group, syscall.SIGKILL) })
	return group
}

// interrupted sends the signal to a ratchet done whose gate is running, and
// checks that the gate's processes are gone and that the step is not closed.
func interrupted(t *testing.T, binary string, signal syscall.Signal) {
	t.Helper()
	workspace := gatedWorkspace(t, `"sh ../run"`, map[string]string{
		"run": "ps -o pgid= -p $$ >../group\nsleep 60\n",
	})
	running := exec.CommandContext(t.Context(), binary, "done", theStep(t, binary, workspace))
	running.Dir, running.Env = workspace, testutil.MakeEnv()
	var said strings.Builder
	running.Stderr = &said
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = running.Process.Kill() })
	group := commandGroup(t, workspace)
	if err := running.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}

	err := running.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("the close ended with %v\n%s", err, said.String())
	}
	if err := syscall.Kill(-group, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the command's group is still there: %v", err)
	}
	record, err := os.ReadFile(filepath.Join(workspace, "plans/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(record), `"event":`) || !strings.Contains(string(record), "- [x] x") {
		t.Errorf("plan:\n%s", record)
	}
}

// saidDone gives the workspace's step the ack "reviewed", and says that it is
// done, which leaves it waiting for the ack. The files that the gate's command
// writes and waits for are then taken away again.
func saidDone(t *testing.T, binary, workspace, step string) {
	t.Helper()
	path := filepath.Join(workspace, "plans/a.md")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte("## Step\n\n"),
		[]byte("## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n"), 1)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), binary, "done", step)
	cmd.Dir, cmd.Env = workspace, testutil.MakeEnv()
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	for _, name := range []string{"go", "group", "finished"} {
		if err := os.Remove(filepath.Join(workspace, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// closedOutput runs ratchet gate, ratchet done or the last ack of a step, whose
// gate runs again with no fingerprint to reuse, with the reader of the streams
// gone. Standard error is read up to the first command's first line when it is
// one of them, and standard output is closed from the start.
func closedOutput(t *testing.T, binary, command string, stdout, stderr bool) {
	t.Helper()
	workspace := gatedWorkspace(t, `"sh ../run"`, map[string]string{
		"run": "ps -o pgid= -p $$ >../group\necho one\nwhile [ ! -e ../go ]; do sleep 0.01; done\necho two\n" +
			"sleep 0.2\necho three\n: >../finished\n",
	})
	step := theStep(t, binary, workspace)
	args := []string{command, step}
	if command == "ack" {
		saidDone(t, binary, workspace, step)
		args = []string{"plan", "append", "ack", step, "reviewed"}
	}
	running := exec.CommandContext(t.Context(), binary, args...)
	running.Dir, running.Env = workspace, testutil.MakeEnv()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = read.Close(), write.Close() })
	var document, said strings.Builder
	running.Stdout, running.Stderr = &document, &said
	if stdout {
		running.Stdout = write
	}
	if stderr {
		running.Stderr = write
	} else {
		if err := read.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = running.Process.Kill() })
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	group := commandGroup(t, workspace)
	if stderr {
		lines := bufio.NewReader(read)
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatalf("read %q, %v", line, err)
		}
		if line == "ratchet: running 1 command\n" {
			// A close says how many commands it will run first (AGC-15).
			line, err = lines.ReadString('\n')
			if err != nil {
				t.Fatalf("read %q, %v", line, err)
			}
		}
		if line != "1| one\n" {
			t.Fatalf("read %q, want the first command line", line)
		}
		if err := read.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(workspace, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	err = running.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("the gate ended with %v\n%s", err, said.String())
	}
	if status, _ := exit.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGPIPE {
		t.Errorf("the gate ended with %v, want SIGPIPE\n%s", exit, said.String())
	}
	if _, err := os.Stat(filepath.Join(workspace, "finished")); err != nil {
		t.Errorf("the command did not run to its end: %v", err)
	}
	if err := syscall.Kill(-group, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the command's group is still there: %v", err)
	}
	record, err := os.ReadFile(filepath.Join(workspace, "plans/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	gates := map[string]int{"gate": 1, "done": 1, "ack": 2}[command]
	if strings.Count(string(record), `"event":"gate"`) != gates || !strings.Contains(string(record), `"exit":0`) {
		t.Errorf("record:\n%s", record)
	}
	if want := map[string]int{"gate": 0, "done": 1, "ack": 1}[command]; strings.Count(string(record), `"event":"close"`) != want {
		t.Errorf("want %d close rows:\n%s", want, record)
	}
	// The stream that still has its reader gets what is for it.
	if !stdout && !strings.Contains(document.String(), "passed") {
		t.Errorf("standard output %q", document.String())
	}
	if !stderr && !strings.Contains(said.String(), "1| three\n") {
		t.Errorf("standard error %q", said.String())
	}
}

// Git sets GIT_DIR for its hooks, so a check or a gate run in one has it, and it
// names another repository than the plan's.
func gateUnderGitDir(t *testing.T, binary string) {
	t.Helper()
	workspace := gatedWorkspace(t, `"git rev-parse --show-toplevel"`, map[string]string{
		"ratchet.json":   `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}, "logs": "app/logs"}}`,
		"app/.gitignore": "/logs/\n",
		"other/file":     "",
	})
	app, other := filepath.Join(workspace, "app"), filepath.Join(workspace, "other")
	git := func(dir string, args ...string) {
		t.Helper()
		output(t, testutil.MakeEnv(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	}
	for _, repo := range []string{app, other} {
		git(repo, "init", "-q")
		git(repo, "add", "-A")
		git(repo, "commit", "-qm", "first")
	}
	indexes := func() string {
		var all strings.Builder
		for _, repo := range []string{app, other} {
			index, err := os.ReadFile(filepath.Join(repo, ".git/index"))
			if err != nil {
				t.Fatal(err)
			}
			all.Write(index)
		}
		return all.String()
	}
	before := indexes()
	env := testutil.MakeEnv("GIT_DIR="+other+"/.git", "GIT_INDEX_FILE="+other+"/.git/index", "GIT_WORK_TREE="+other)
	run := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir, cmd.Env = workspace, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("check")
	if out := run("gate", theStep(t, binary, workspace)); !strings.Contains(out, "1| "+app+"\n") {
		t.Errorf("the command did not use the repository of the mapping:\n%s", out)
	}
	record, err := os.ReadFile(filepath.Join(workspace, "plans/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(record), "null") || !strings.Contains(string(record), `"before":{"app":"`) {
		t.Errorf("no fingerprint was taken:\n%s", record)
	}
	if indexes() != before {
		t.Error("a repository's index was written")
	}
}

// stoppedGate sends the signal to a ratchet gate while its second command runs,
// and looks at the plan's detail view before and after.
func stoppedGate(t *testing.T, binary string, sent syscall.Signal) {
	t.Helper()
	workspace := gatedWorkspace(t, `"true", "ps -o pgid= -p $$ >../group; sleep 100"`, nil)
	ratchet := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir, cmd.Env = workspace, testutil.MakeEnv()
		return cmd
	}
	view := func() string {
		out, err := ratchet("list", "a").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	var stdout, stderr strings.Builder
	running := ratchet("gate", theStep(t, binary, workspace))
	running.Stdout, running.Stderr = &stdout, &stderr
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = running.Process.Kill() })
	group := commandGroup(t, workspace)
	if got := view(); !strings.Contains(got, "a gate has been running since ") {
		t.Errorf("while the gate runs:\n%s", got)
	}

	if err := running.Process.Signal(sent); err != nil {
		t.Fatal(err)
	}
	err := running.Wait()
	if sent == syscall.SIGKILL {
		if got := view(); !strings.Contains(got, "was interrupted") || strings.Contains(got, "failed") {
			t.Errorf("after a kill:\n%s", got)
		}
		return
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("the gate ended with %v\n%s", err, stderr.String())
	}
	if err := syscall.Kill(-group, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the command's group is still there: %v", err)
	}
	record, err := os.ReadFile(filepath.Join(workspace, "plans/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(record), `"event":"gate"`) != 1 || !strings.Contains(stdout.String(), "canceled") {
		t.Errorf("stdout:\n%s\nrecord:\n%s", stdout.String(), record)
	}
}
