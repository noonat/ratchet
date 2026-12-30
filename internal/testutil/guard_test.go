package testutil_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestChangingTheUsersFilesFailsThePackage(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-8/3")

	// Paths are relative to the made-up user's home folder.
	tests := []struct {
		name string
		// variable is set to folder, when folder is not empty.
		variable string
		folder   string
		verb     string
		path     string
		// want is what the failure says about the path. It is empty when the
		// package passes.
		want string
	}{
		{
			name: "config",
			verb: "write",
			path: ".config/ratchet/ratchet.json",
			want: "created",
		},
		{
			name: "state",
			verb: "write",
			path: ".local/state/ratchet/x",
			want: "created",
		},
		{
			name: "a folder named runs elsewhere in state",
			verb: "write",
			path: ".local/state/ratchet/x/runs/a",
			want: "created",
		},
		{
			name: "a folder named runs in config",
			verb: "write",
			path: ".config/ratchet/runs/a",
			want: "created",
		},
		{
			name: "another run's lock",
			verb: "write",
			path: ".local/state/ratchet/runs/a.lock",
		},
		{
			name: "another gate's slot",
			verb: "write",
			path: ".local/state/ratchet/slots/1",
		},
		{
			name:     "the machine's first lock",
			variable: "XDG_STATE_HOME",
			folder:   "s",
			verb:     "write",
			path:     "s/ratchet/slots/1",
		},
		{
			name: "data",
			verb: "remove",
			path: ".local/share/ratchet/plugin",
			want: "deleted",
		},
		{
			name: "settings",
			verb: "write",
			path: ".claude/settings.json",
			want: "changed",
		},
		{
			name: "plugin list",
			verb: "write",
			path: ".claude/plugins/installed_plugins.json",
			want: "changed",
		},
		{
			name:     "XDG_CONFIG_HOME",
			variable: "XDG_CONFIG_HOME",
			folder:   "c",
			verb:     "write",
			path:     "c/ratchet/x",
			want:     "created",
		},
		{
			name:     "XDG_STATE_HOME",
			variable: "XDG_STATE_HOME",
			folder:   "s",
			verb:     "write",
			path:     "s/ratchet/x",
			want:     "created",
		},
		{
			name:     "XDG_DATA_HOME",
			variable: "XDG_DATA_HOME",
			folder:   "d",
			verb:     "write",
			path:     "d/ratchet/x",
			want:     "created",
		},
		{
			name:     "CLAUDE_CONFIG_DIR",
			variable: "CLAUDE_CONFIG_DIR",
			folder:   "cc",
			verb:     "write",
			path:     "cc/settings.json",
			want:     "created",
		},
		{
			name: "another program's config",
			verb: "write",
			path: ".config/other/config",
		},
		{
			name: "Claude Code's history",
			verb: "write",
			path: ".claude/history.jsonl",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			u := newUser(t)
			u.file(t, ".local/share/ratchet/plugin", "a plugin")
			u.file(t, ".claude/settings.json", `{"a secret": 1}`)
			u.file(t, ".claude/plugins/installed_plugins.json", "{}")
			u.file(t, ".local/state/ratchet/slots/1", "free")
			if tt.folder != "" {
				u.env[tt.variable] = filepath.Join(u.home, tt.folder)
			}
			path := filepath.Join(u.home, tt.path)

			out, err := u.run(t, tt.verb+" "+path)
			if tt.want == "" {
				if err != nil {
					t.Errorf("the child failed: %v\n%s", err, out)
				}
				return
			}
			if err == nil || !strings.Contains(out, "\n"+tt.want+" "+path+"\n") {
				t.Errorf("the child did not fail with %q: %v\n%s", tt.want+" "+path, err, out)
			}
			if strings.Contains(out, "a secret") {
				t.Errorf("the failure printed a file's content:\n%s", out)
			}
		})
	}
}

func TestSnapshotFollowsALinkToAWatchedPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	watched := filepath.Join(dir, "ratchet")
	if err := os.Symlink(target, watched); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(target, "link")
	if err := os.Symlink("one", link); err != nil {
		t.Fatal(err)
	}
	before := testutil.Snapshot(watched)

	if err := os.WriteFile(filepath.Join(target, "new"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("two", link); err != nil {
		t.Fatal(err)
	}

	got := testutil.Differences(before, testutil.Snapshot(watched))
	want := []string{"changed " + watched + "/link", "created " + watched + "/new"}
	if !slices.Equal(got, want) {
		t.Errorf("differences = %q, want %q", got, want)
	}
}
