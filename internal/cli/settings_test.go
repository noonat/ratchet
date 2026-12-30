package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
)

func session(dir string, env []string, git git.Git, args ...string) ran {
	var stdout, stderr strings.Builder
	code := Run(Process{
		Args: args, Stdout: &stdout, Stderr: &stderr, Dir: dir,
		Env: append([]string{"RATCHET_GATE_SLOTS=0"}, env...), Git: git,
	})
	return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func succeeded(t *testing.T, got ran) {
	t.Helper()
	if got.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", got.code, got.stdout, got.stderr)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func refusalOf(t *testing.T, got ran, code api.Code) *api.Refusal {
	t.Helper()
	if got.code == 0 {
		t.Fatalf("wanted %s: %+v", code, got)
	}
	var doc api.ErrorDocument
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Error == nil {
		var results api.Results
		decode(t, got.stdout, &results)
		if len(results.Results) == 1 {
			doc.Error = results.Results[0].Error
		}
	}
	if doc.Error == nil || doc.Error.Code != code {
		t.Fatalf("wanted %s: %+v", code, got)
	}
	return doc.Error
}

func TestWorkspaceCommandsValidateBeforeWriting(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-7/1")
	testutil.Covers(t, "DIS-7/2")
	testutil.Covers(t, "DIS-6/6")
	root := tree(t, nil)
	path := filepath.Join(root, "ratchet.json")
	succeeded(t, command(root, "workspace", "init"))
	succeeded(t, command(root, "check"))
	before := readFile(t, path)
	_ = refusalOf(t, command(root, "workspace", "map", "app", "missing", "--json"), api.CodeNoSuchPath)
	_ = refusalOf(t, command(root, "workspace", "plans", "missing", "--json"), api.CodeNoSuchPath)
	put(t, root+"/repo/.git/HEAD", "ref: refs/heads/main\n")
	put(t, root+"/repo/sub/f", "")
	refusal := refusalOf(t, command(root, "workspace", "map", "app", "repo/sub", "--json"), api.CodeBadSettings)
	if !strings.Contains(refusal.Message, root+"/repo") || readFile(t, path) != before {
		t.Fatalf("unexpected subfolder refusal or write: %+v", refusal)
	}
	put(t, path, `{"version":1,"workspace":{"repos":{"app":"repo/sub"}}}`)
	got := command(root, "check")
	if got.code != 1 || !strings.Contains(got.stdout, "subfolder of the git work tree at "+root+"/repo") {
		t.Fatalf("check: %+v", got)
	}
	succeeded(t, command(root, "workspace", "map", "app", "repo"))
	succeeded(t, command(root, "workspace", "plans", "."))
	succeeded(t, command(root, "check"))
	got = command(root, "workspace", "map", "other", ".")
	succeeded(t, got)
	if !strings.Contains(got.stderr, "gate passes will not be reused and a run will be refused") {
		t.Fatal(got.stderr)
	}
}

func TestWorkspaceCommandsKeepTrackedSettings(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-7/4")
	testutil.Covers(t, "DIS-7/5")
	root := tree(t, nil)
	gitIn(t, root, "init")
	put(t, root+"/.git/info/exclude", "# keep this\n")
	g, err := git.New(git.Config{Env: os.Environ(), TempDir: root})
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ran { return session(root, []string{"CLAUDECODE=1"}, g, args...) }
	got := run("workspace", "init")
	succeeded(t, got)
	if !strings.Contains(got.stderr, "/ratchet.json") || readFile(t, root+"/.git/info/exclude") != "# keep this\n" {
		t.Fatalf("init: %+v", got)
	}
	path := root + "/ratchet.json"
	before := readFile(t, path)
	gitIn(t, root, "add", "ratchet.json")
	refusal := refusalOf(t, run("workspace", "map", "app", ".", "--json"), api.CodeSettingsTracked)
	if !strings.Contains(refusal.Change, `"app": "."`) || !strings.Contains(refusal.Message, filepath.Dir(root)) {
		t.Fatalf("tracked refusal: %+v", refusal)
	}
	denied := refusalOf(t, run("workspace", "commits", "agent", "--json"), api.CodeNotAllowed)
	if denied.Change != "" || len(denied.Fix) != 0 || !strings.Contains(denied.Message, "a user must") || readFile(t, path) != before {
		t.Fatalf("settings changed or the refusal disclosed a fix: %+v", denied)
	}
}

func TestOnlyAUserCanLoosenSettings(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "AGC-21/1")
	testutil.Covers(t, "AGC-21/2")
	root := tree(t, nil)
	env := []string{"CLAUDECODE=1", "XDG_CONFIG_HOME=" + root + "/config"}
	run := func(args ...string) ran { return session(root, env, nil, args...) }
	_ = refusalOf(t, run("workspace", "approval", "none", "--global", "--json"), api.CodeNotAllowed)
	if _, err := os.Stat(root + "/config"); !os.IsNotExist(err) {
		t.Fatalf("global settings should be absent: %v", err)
	}
	succeeded(t, run("workspace", "init"))
	succeeded(t, run("workspace", "approval", "eyeball"))
	succeeded(t, run("workspace", "commits", "agent", "--by", "user"))
	succeeded(t, run("workspace", "approval", "none", "--global", "--by", "user"))
	succeeded(t, run("workspace", "commits", "user", "--global"))
	got := readFile(t, root+"/config/ratchet/ratchet.json")
	if !strings.Contains(got, `"approval": "none"`) || !strings.Contains(got, `"commits": "user"`) {
		t.Fatal(got)
	}
}

func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func TestWorkspaceEditsValidateEveryCandidatePath(t *testing.T) {
	t.Parallel()
	root := tree(t, nil)
	path := root + "/ratchet.json"
	before := `{"version":1,"workspace":{"repos":{"obsolete":"missing"},"plans":["also-missing"]}}`
	put(t, path, before)
	refusal := refusalOf(t, command(root, "workspace", "commits", "user", "--json"), api.CodeBadSettings)
	if !strings.Contains(refusal.Message, "workspace.plans") || !strings.Contains(refusal.Message, "and 1 more") || readFile(t, path) != before {
		t.Fatalf("%+v", refusal)
	}
	put(t, root+"/also-missing/.keep", "")
	before = readFile(t, path)
	refusal = refusalOf(t, command(root, "workspace", "commits", "user", "--json"), api.CodeBadSettings)
	if !strings.Contains(refusal.Message, "workspace.repos.obsolete") || readFile(t, path) != before {
		t.Fatalf("%+v", refusal)
	}
	succeeded(t, command(root, "workspace", "map", "obsolete", "."))
	succeeded(t, command(root, "check"))
}
