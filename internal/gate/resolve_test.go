package gate_test

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

//go:embed testdata/gates.md
var gatesPlan []byte

// workspace writes the files under a new folder and returns the folder and its
// workspace, which maps app and web to the folders of those names.
func workspace(t *testing.T, files map[string]string) (string, *scope.Workspace) {
	t.Helper()
	root := t.TempDir()
	all := map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"repos": {"app": "app", "web": "web"}}}`,
		"app/sub/keep": "",
		"web/keep":     "",
	}
	for name, content := range files {
		all[name] = content
	}
	for name, content := range all {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := scope.Find(scope.Request{Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	return root, w
}

// stepGate returns the gate of the fixture's step with that number, from 0.
func stepGate(t *testing.T, step int) []status.Command {
	t.Helper()
	p := plan.Parse(gatesPlan)
	var steps []plan.Section
	for _, s := range p.Sections {
		if s.Kind == plan.SectionKindStep {
			steps = append(steps, s)
		}
	}
	commands, err := status.Gate(p, steps[step])
	if err != nil {
		t.Fatal(err)
	}
	return commands
}

// ran runs a step of the fixture and returns what its commands wrote, by the
// folder they wrote it in.
func ran(t *testing.T, step int) map[string]string {
	t.Helper()
	root, w := workspace(t, nil)
	commands, err := gate.Resolve(w, stepGate(t, step))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range run(t, host(), commands...) {
		if r.Outcome != gate.OutcomePassed {
			t.Fatalf("result %+v", r)
		}
	}
	wrote := map[string]string{}
	for _, folder := range []string{"app", "app/sub", "web"} {
		if path := filepath.Join(root, folder, "ran"); exists(path) {
			wrote[folder] = read(t, path)
		}
	}
	return wrote
}

func TestAStepRunsThePlansGatesThenItsOwn(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "FMT-9/1")

	if wrote := ran(t, 0); wrote["app"] != "A\nB\n" {
		t.Errorf("the step with a block wrote %q", wrote)
	}
	if wrote := ran(t, 1); len(wrote) != 1 || wrote["app"] != "A\n" {
		t.Errorf("the step with no block wrote %q", wrote)
	}
}

func TestACommandRunsOnceInEachPlace(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "FMT-9/2")

	// "echo A" is declared four times: twice at the root of app, where it runs
	// once, and in another folder and another repository.
	wrote := ran(t, 0)
	if wrote["app"] != "A\nB\n" || wrote["app/sub"] != "A\n" || wrote["web"] != "A\n" {
		t.Errorf("wrote %q", wrote)
	}
}

func TestResolveKeepsTheDeclaredCommandAndMapsItsFolder(t *testing.T) {
	t.Parallel()

	root, w := workspace(t, map[string]string{
		"web/ratchet.json": `{"version": 1, "repository": {"timeout": "3m"}}`,
	})
	commands, err := gate.Resolve(w, []status.Command{
		{
			Run:     "make",
			Repo:    "app",
			Dir:     "sub",
			Timeout: time.Second,
		},
		{
			Run:  "make",
			Repo: "web",
			Dir:  "build",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []gate.Command{
		{
			Run:     "make",
			Repo:    "app",
			Dir:     "sub",
			Folder:  filepath.Join(real, "app/sub"),
			Timeout: time.Second,
		},
		{
			Run:         "make",
			Repo:        "web",
			Dir:         "build",
			Folder:      filepath.Join(real, "web/build"),
			RepoTimeout: 3 * time.Minute,
		},
	}
	for i, got := range commands {
		if got != want[i] {
			t.Errorf("command %+v, want %+v", got, want[i])
		}
	}
	if len(commands) != len(want) {
		t.Errorf("%d commands", len(commands))
	}
}

func TestAGateThatCannotBeResolvedRunsNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		repo  string
		dir   string
		want  string
	}{
		{
			name:  "a repository that is not mapped",
			files: nil,
			repo:  "api",
			dir:   ".",
			want:  `"api"`,
		},
		{
			name:  "a folder that leaves its repository",
			files: nil,
			repo:  "app",
			dir:   "../web",
			want:  "outside the repository",
		},
		{
			name:  "a settings file with a fault",
			files: map[string]string{"app/ratchet.json": `{"version": 1, "repository": {"timeout": "3"}}`},
			repo:  "app",
			dir:   ".",
			want:  "timeout",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, w := workspace(t, tt.files)
			commands, err := gate.Resolve(w, []status.Command{{
				Run:  "true",
				Repo: "web",
				Dir:  ".",
			}, {
				Run:  "true",
				Repo: tt.repo,
				Dir:  tt.dir,
			}})
			if commands != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("commands %+v: %v", commands, err)
			}
		})
	}
}

// The first command has no timeout of its own and the second has one, in one
// repository with a short timeout.
func TestTheTimeoutOfARepositoryStopsACommand(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-2/3")

	_, w := workspace(t, map[string]string{
		"app/ratchet.json": `{"version": 1, "repository": {"timeout": "300ms"}}`,
	})
	commands, err := gate.Resolve(w, []status.Command{
		{
			Run:  "sleep 5",
			Repo: "app",
			Dir:  ".",
		},
		// It runs for longer than the repository's timeout, and its own lets
		// it.
		{
			Run:     "sleep 0.6; echo done >ran",
			Repo:    "app",
			Dir:     "sub",
			Timeout: 10 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	results := gate.Run(t.Context(), gate.Gate{Commands: commands, Proofs: t.TempDir(), Starter: host()})
	wantOutcomes(t, results, gate.OutcomeTimedOut, gate.OutcomePassed)
}
