package scope_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/scope"
)

func TestTheUsersDefaults(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/8")

	root := tree(t, map[string]string{
		"config/ratchet/ratchet.json":       `{"version": 1, "defaults": {"commits": "agent"}}`,
		"home/.config/ratchet/ratchet.json": `{"version": 1, "defaults": {"approval": "eyeball"}}`,
		"empty/":                            "",
	})
	config, home := "XDG_CONFIG_HOME="+root+"/config", "HOME="+root+"/home"
	for _, test := range []struct {
		environment []string
		commits     scope.Commits
		approval    scope.Approval
	}{
		{
			environment: []string{config, home},
			commits:     scope.CommitsAgent,
			approval:    scope.ApprovalNone,
		},
		{
			environment: []string{home},
			commits:     scope.CommitsUser,
			approval:    scope.ApprovalEyeball,
		},
		{
			environment: []string{"XDG_CONFIG_HOME=", home},
			commits:     scope.CommitsUser,
			approval:    scope.ApprovalEyeball,
		},
		{
			environment: []string{"XDG_CONFIG_HOME=config", home},
			commits:     scope.CommitsUser,
			approval:    scope.ApprovalEyeball,
		},
		// The last of two wins.
		{
			environment: []string{config, "XDG_CONFIG_HOME=" + root + "/empty"},
			commits:     scope.CommitsUser,
			approval:    scope.ApprovalNone,
		},
		{
			environment: nil,
			commits:     scope.CommitsUser,
			approval:    scope.ApprovalNone,
		},
	} {
		defaults, err := scope.UserDefaults(test.environment)
		if err != nil {
			t.Fatal(err)
		}
		if c, a := scope.CommitsFor(nil, defaults), scope.ApprovalFor(nil, defaults); c != test.commits || a != test.approval {
			t.Errorf("%q: commits %s, approval %s", test.environment, c, a)
		}
	}

	// A relative HOME is ignored, though a file is there from the test's own
	// working directory.
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(here, filepath.Join(root, "home"))
	if err != nil {
		t.Fatal(err)
	}
	if defaults, err := scope.UserDefaults([]string{"HOME=" + relative}); err != nil || defaults != nil {
		t.Errorf("a relative HOME: %+v, %v", defaults, err)
	}

	// The workspace's value wins over the default.
	agent := &scope.Defaults{Commits: scope.CommitsAgent}
	if got := scope.CommitsFor(&scope.WorkspaceObject{}, agent); got != scope.CommitsAgent {
		t.Errorf("with no value in the workspace: %s", got)
	}
	if got := scope.CommitsFor(&scope.WorkspaceObject{Commits: scope.CommitsUser}, agent); got != scope.CommitsUser {
		t.Errorf("with a value in the workspace: %s", got)
	}
}

func TestAWorkspaceOnlyTurnsApprovalOn(t *testing.T) {
	t.Parallel()

	const on, off = scope.ApprovalEyeball, scope.ApprovalNone
	for _, test := range []struct {
		workspace scope.Approval
		user      scope.Approval
		want      scope.Approval
	}{
		{
			workspace: "",
			user:      "",
			want:      off,
		}, {
			workspace: on,
			user:      "",
			want:      on,
		}, {
			workspace: off,
			user:      "",
			want:      off,
		}, {
			workspace: "",
			user:      on,
			want:      on,
		}, {
			workspace: off,
			user:      on,
			want:      on,
		}, {
			workspace: on,
			user:      off,
			want:      on,
		}, {
			workspace: "",
			user:      off,
			want:      off,
		},
	} {
		got := scope.ApprovalFor(&scope.WorkspaceObject{Approval: test.workspace}, &scope.Defaults{Approval: test.user})
		if got != test.want {
			t.Errorf("workspace %q, user %q: got %q", test.workspace, test.user, got)
		}
	}
	if got := scope.ApprovalFor(nil, nil); got != off {
		t.Errorf("with neither: %q", got)
	}
}

func TestABadUsersFileIsRefused(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet/ratchet.json":    `{"version": 1, "workspace": {}}`,
		"d/ratchet/ratchet.json/": "",
	})
	_, err := scope.UserDefaults([]string{"XDG_CONFIG_HOME=" + root})
	_ = refused(t, err, api.CodeBadSettings, filepath.Join(root, "ratchet/ratchet.json")+":1: ", "the user's file holds only")
	_, err = scope.UserDefaults([]string{"XDG_CONFIG_HOME=" + root + "/d"})
	_ = refused(t, err, api.CodeIO, "not a regular file")
}

func TestTheUsersFileMetByTheSearch(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"config/ratchet/ratchet.json": `{"version": 1, "defaults": {}}`})
	environment := []string{"XDG_CONFIG_HOME=" + root + "/config"}
	// It has no "workspace" object, so it is passed over and not refused for its
	// "defaults".
	dir := filepath.Join(root, "config/ratchet")
	w, err := scope.Find(scope.Request{Dir: dir, Env: environment})
	if err != nil || w != nil {
		t.Fatal(w, err)
	}
	_, err = scope.Find(scope.Request{Dir: dir, Workspace: "ratchet.json", Env: environment})
	_ = refused(t, err, api.CodeBadSettings, `has no "workspace" object`)
}

func TestQuote(t *testing.T) {
	t.Parallel()

	for arg, want := range map[string]string{
		"/a/b-c_d.json":   "/a/b-c_d.json",
		"":                "''",
		"a b":             "'a b'",
		"it's":            `'it'\''s'`,
		"$(x)":            "'$(x)'",
		"~":               "'~'",
		"a\nb":            `$'a\x0ab'`,
		"evil\x1b[31m.md": `$'evil\x1b[31m.md'`,
		"a'\\\t\u202e":    `$'a\'\\\x09\xe2\x80\xae'`,
		"é\xff":           `$'é\xff'`,
	} {
		if got := scope.Quote(arg); got != want {
			t.Errorf("Quote(%q) is %s, want %s", arg, got, want)
		}
	}
}

// The open itself must not block, since a pipe can take a file's place between
// a look at the path and the open.
func TestOpeningAPipeDoesNotBlock(t *testing.T) {
	t.Parallel()

	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := scope.OpenRegular(pipe)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || err.Error() != "it is not a regular file" {
			t.Errorf("got %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Error("the open blocked")
	}
}

// The shell turns a quoted argument back into the bytes it was made from.
func TestAShellReadsBackWhatIsQuoted(t *testing.T) {
	t.Parallel()

	for _, arg := range []string{"evil\x1b[31m.md", "a'b\\c\n\td", "\u202e\u2028é\xff 0f", "\x01" + "23"} {
		out, err := exec.CommandContext(t.Context(), "bash", "-c", "printf %s "+scope.Quote(arg)).Output()
		if err != nil || string(out) != arg {
			t.Errorf("%q came back as %q, %v", arg, out, err)
		}
	}
}
