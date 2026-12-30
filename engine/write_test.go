package engine_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// setPriority sets the level of the plan a.md of the folder, and returns what
// the file then holds.
func setPriority(t *testing.T, e engine.Engine, q scope.Request, level plan.Priority) string {
	t.Helper()
	if err := e.SetPriority(t.Context(), q, "a.md", level); err != nil {
		t.Fatal(err)
	}
	return read(t, filepath.Join(q.Dir, "a.md"))
}

func TestAPriorityKeepsTheRestOfItsLine(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-17/1")
	body := "# A\n\n## S\n\n- [ ] a\n"
	q := folder(t, map[string]string{"a.md": text("1", "priority: P2 # after the audit\n", body)})

	got := setPriority(t, engine.Engine{}, q, plan.PriorityP0)

	if want := text("1", "priority: P0 # after the audit\n", body); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAPriorityLeavesAReadyPlanReady(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-17/2")
	content := text("1", "", "# A\n\n## S\n\n- [ ] a\n")
	hashes, err := status.Hash(plan.Parse([]byte(content)))
	if err != nil {
		t.Fatal(err)
	}
	ready := record(t, content, plan.Row{
		At: at(0), Event: plan.EventReady, By: plan.RoleUser, Contract: hashes.Contract, Text: hashes.Text,
	})
	q := folder(t, map[string]string{"a.md": ready})
	// A run holds the plan, which a priority does not wait for.
	e := engine.Engine{Run: func(string) (*api.Run, error) { return &api.Run{}, nil }}
	stillReady := func() {
		t.Helper()
		d := detail(t, engine.Engine{}, q, "a.md")
		if d.Word != status.WordReady || len(d.Flags) != 0 {
			t.Errorf("shown as %q with %v", d.Word, d.Flags)
		}
	}
	stillReady()

	got := setPriority(t, e, q, plan.PriorityP1)

	want := strings.Replace(ready, "plan: p-11111111\n", "plan: p-11111111\npriority: P1\n", 1)
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	stillReady()
	if got := setPriority(t, e, q, ""); got != ready {
		t.Errorf("removing it gave %q, want %q", got, ready)
	}
}

func TestSettingTheSamePriorityLeavesTheFile(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-17/3")
	q := folder(t, map[string]string{
		"a.md": text("1", "priority: P2\n", "# A\n"),
		"b.md": text("2", "", "# B\n"),
	})
	for name, level := range map[string]plan.Priority{"a.md": plan.PriorityP2, "b.md": ""} {
		path := filepath.Join(q.Dir, name)
		old := at(0)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}

		if err := (engine.Engine{}).SetPriority(t.Context(), q, name, level); err != nil {
			t.Fatal(err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(old) {
			t.Errorf("%s was written at %v", name, info.ModTime())
		}
	}
}

func TestAPriorityThatIsRefused(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		content string
		level   plan.Priority
		code    api.Code
		mode    fs.FileMode
	}{
		"front matter with an error": {
			content: text("1", "colour: red\n", "# A\n"),
			level:   plan.PriorityP1,
			code:    api.CodeUnreadablePlan,
			mode:    0o644,
		},
		"a read-only file": {
			content: text("1", "", "# A\n"),
			level:   plan.PriorityP1,
			code:    api.CodeIO,
			mode:    0o444,
		},
		"no such level": {
			content: text("1", "", "# A\n"),
			level:   "P9",
			code:    api.CodeUsage,
			mode:    0o644,
		},
	} {
		q := folder(t, map[string]string{"a.md": c.content})
		path := filepath.Join(q.Dir, "a.md")
		if err := os.Chmod(path, c.mode); err != nil {
			t.Fatal(err)
		}

		err := (engine.Engine{}).SetPriority(t.Context(), q, "a.md", c.level)

		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != c.code {
			t.Errorf("%s: %v", name, err)
		} else if c.code != api.CodeUsage && refusal.Path != "a.md" {
			t.Errorf("%s: path %q", name, refusal.Path)
		} else if fix := []string{"ratchet check a.md --dir ."}; c.code == api.CodeUnreadablePlan && !slices.Equal(refusal.Fix, fix) {
			t.Errorf("%s: fix %q", name, refusal.Fix)
		}
		if got := read(t, path); got != c.content {
			t.Errorf("%s: the file holds %q", name, got)
		}
	}

	// A body with an error has no status, and its priority can still be set.
	body := "## S\n\n- [ ] a\n- [ ] a\n"
	q := folder(t, map[string]string{"a.md": text("1", "", body)})
	if got := setPriority(t, engine.Engine{}, q, plan.PriorityP1); got != text("1", "priority: P1\n", body) {
		t.Errorf("got %q", got)
	}
}

func TestACanceledPriorityChangeSaysSo(t *testing.T) {
	t.Parallel()
	content := text("1", "", "# A\n")
	q := folder(t, map[string]string{"a.md": content})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := (engine.Engine{}).SetPriority(ctx, q, "a.md", plan.PriorityP1)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
	if got := read(t, filepath.Join(q.Dir, "a.md")); got != content {
		t.Errorf("got %q", got)
	}
}

// folderFails flushes a file and fails to flush a folder.
func folderFails(f *os.File) error {
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return errors.New("input/output error")
	}
	return f.Sync()
}

// The priority was changed, and a caller has to be able to tell.
func TestAPriorityWhoseFolderIsNotFlushedSaysSo(t *testing.T) {
	t.Parallel()
	content := text("1", "", "# A\n")
	q := folder(t, map[string]string{"a.md": content})

	err := engine.WithWriter(engine.Engine{}, files.Writer{Sync: folderFails}).SetPriority(t.Context(), q, "a.md", plan.PriorityP1)

	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeIO || refusal.Path != "a.md" || !strings.Contains(refusal.Message, "was changed") {
		t.Errorf("error %v", err)
	}
	var unflushed *engine.UnflushedError
	if !errors.As(err, &unflushed) {
		t.Errorf("not an unflushed one: %v", err)
	}
	if got := read(t, filepath.Join(q.Dir, "a.md")); got != text("1", "priority: P1\n", "# A\n") {
		t.Errorf("got %q", got)
	}
}

// A program built on Ratchet writes its own files with these, by the rules of
// CON-1.
func TestTheExportedWrite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, link := filepath.Join(dir, "state"), filepath.Join(dir, "link")
	e := engine.Engine{}
	adds := func(content []byte) ([]byte, error) { return append(content, "x\n"...), nil }

	if err := e.Write(ctx, path, adds); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	if err := e.Create(ctx, path, adds); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("state", link); err != nil {
		t.Fatal(err)
	}
	if err := e.Write(ctx, link, adds); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != "x\nx\n" {
		t.Errorf("got %q", got)
	}
	// The error of a flush that fails can be told from one that wrote nothing.
	var unflushed *engine.UnflushedError
	if err := engine.WithWriter(e, files.Writer{Sync: folderFails}).Write(ctx, path, adds); !errors.As(err, &unflushed) {
		t.Errorf("a flush that fails: %v", err)
	}
	if got := read(t, path); got != "x\nx\nx\n" {
		t.Errorf("got %q", got)
	}

	// The write removes what a dead writer left, as Ratchet's own does.
	leftover := filepath.Join(dir, ".state.ratchet-"+strings.Repeat("A", 26)+".tmp")
	if err := os.WriteFile(leftover, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.Write(ctx, path, adds); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(leftover); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the leftover is there:", err)
	}
}

// SetPriority takes the path that every command's change takes, so a copy of
// the plan stops it (ID-2).
func TestAPriorityOfAPlanWithACopyIsRefused(t *testing.T) {
	t.Parallel()
	content := text("1", "", "# A\n")
	q := folder(t, map[string]string{
		"a.md": content,
		"b.md": content,
	})

	err := (engine.Engine{}).SetPriority(t.Context(), q, "a.md", plan.PriorityP1)

	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeDuplicatePlanID || refusal.Path != "a.md" {
		t.Errorf("error %v", err)
	}
	if got := read(t, filepath.Join(q.Dir, "a.md")); got != content {
		t.Errorf("got %q", got)
	}
}

func TestAPriorityIsNotSetOnAnotherPlan(t *testing.T) {
	t.Parallel()
	q := folder(t, map[string]string{"a.md": text("1", "", "# A\n")})
	other := text("2", "", "# B\n")
	e := engine.WithWriter(engine.Engine{}, meanwhile(t, q.Dir+"/a.md", other))

	err := e.SetPriority(t.Context(), q, "a.md", plan.PriorityP1)

	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeIDChanged {
		t.Errorf("error %v", err)
	}
	if got := read(t, filepath.Join(q.Dir, "a.md")); got != other {
		t.Errorf("got %q", got)
	}
}

// A command whose change was made never says that nothing was written.
func TestACommandWhoseFolderIsNotFlushedSaysThatTheFileChanged(t *testing.T) {
	t.Parallel()
	body := "# A\n\n## S\n\n- [ ] a\n"
	content := text("1", "", body)
	todo := plan.Parse([]byte(content)).Steps()[0].Todos[0].ID
	q := folder(t, map[string]string{
		"a.md": content,
		"b.md": "# B\n",
	})
	e := engine.WithWriter(engine.Engine{}, files.Writer{Sync: folderFails})
	says := func(command string, changed *engine.Changed, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		failed := changed.Results.Results[0].Error
		if failed == nil || failed.Code != api.CodeIO || !strings.Contains(failed.Message, "was changed") ||
			strings.Contains(failed.Message, "nothing was written") {
			t.Errorf("%s: %+v", command, failed)
		}
	}

	changed, err := e.ChangeTodos(t.Context(), q, engine.TodoChange{
		Verb: engine.VerbStart,
		IDs:  []string{todo},
		Caller: engine.Caller{
			By: plan.RoleAgent,
		},
	})
	says("start", changed, err)

	changed, err = e.Init(t.Context(), q, "b.md", "")
	says("init", changed, err)

	var unflushed *engine.UnflushedError
	err = e.Change(t.Context(), q, filepath.Join(q.Dir, "a.md"), plan.SetPriority(plan.PriorityP1).Apply)
	if !errors.As(err, &unflushed) {
		t.Errorf("not an unflushed one: %v", err)
	}
}
