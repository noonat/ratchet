package main

import (
	"debug/buildinfo"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
