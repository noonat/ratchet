package engine_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// Every change goes through one path, which refuses a plan whose ID another
// file has, whatever the edit is (ID-2).
func TestAChangeToADuplicatedPlanIsRefused(t *testing.T) {
	t.Parallel()

	content := text("1", "", "# A\n\n## Step\n\n- [ ] Do\n")
	q := folder(t, map[string]string{"a.md": content, "b.md": content, "c.md": text("2", "", "# C\n")})
	edit := plan.AppendRows(plan.Row{Event: plan.EventPark, At: at(0), By: plan.RoleUser, Reason: "later"})
	for _, name := range []string{"a.md", "b.md"} {
		err := engine.Engine{}.Change(context.Background(), q, q.Dir+"/"+name, edit.Apply)
		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != api.CodeDuplicatePlanID || refusal.Path != name {
			t.Errorf("%s: got %v", name, err)
		}
		if got := read(t, q.Dir+"/"+name); got != content {
			t.Errorf("%s was changed:\n%s", name, got)
		}
	}
	if err := (engine.Engine{}).Change(context.Background(), q, q.Dir+"/c.md", edit.Apply); err != nil {
		t.Errorf("got %v", err)
	}
}

// A random source that repeats an ID of the scope is read again, also for an ID
// that only a plan with errors has.
func TestANewIDIsNoneOfTheScopes(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{
		"a.md": text("1", "", "# A\n"),
		"b.md": "---\nratchet: 1\nplan: p-22222222\nbogus\n---\n",
	})
	random := []byte{0x11, 0x11, 0x11, 0x11, 0x22, 0x22, 0x22, 0x22, 0x0a, 0x0b, 0x0c, 0x0d}
	got, err := engine.Engine{Random: bytes.NewReader(random)}.Init(context.Background(), q, "c.md", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Results.Results[0].PlanID != "p-0a0b0c0d" {
		t.Errorf("got %+v", got.Results.Results[0])
	}

	// A source that gives no other ID is an error, not a loop.
	_, err = engine.Engine{Random: repeating(0x11)}.Init(context.Background(), q, "d.md", "")
	if err == nil {
		t.Error("an ID of the scope was used")
	}
	if _, err := os.Stat(q.Dir + "/d.md"); err == nil {
		t.Error("the file was created")
	}
}

type repeating byte

func (r repeating) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}

// meanwhile writes the file, without the lock, during the first write of it.
func meanwhile(t *testing.T, path, content string) files.Writer {
	t.Helper()
	done := false
	return files.Writer{
		Hook: func(s files.Step) {
			if s != files.StepWritten || done {
				return
			}
			done = true
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Error(err)
			}
		},
	}
}

func TestInitReadsAFileThatAnotherProgramWroteMeanwhile(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		before string
		during string
		title  string
		code   api.Code
		want   string
	}{
		"created": {
			during: "# Theirs\n",
			want:   "---\n\n# Theirs\n",
		},
		"created, with a title": {
			during: "# Theirs\n",
			title:  "Mine",
			code:   api.CodeUsage,
			want:   "# Theirs\n",
		},
		"created with an ID": {
			during: text("3", "", "# C\n"),
			code:   api.CodeHasID,
			want:   text("3", "", "# C\n"),
		},
		"changed": {
			before: "# Old\n",
			during: "# New\n",
			want:   "---\n\n# New\n",
		},
		"changed, to have errors": {
			before: "# Old\n",
			during: "---\nx: 1\n---\n",
			code:   api.CodeUnreadablePlan,
			want:   "---\nx: 1\n---\n",
		},
	} {
		plans := map[string]string{}
		if c.before != "" {
			plans["a.md"] = c.before
		}
		q := folder(t, plans)
		e := engine.WithWriter(engine.Engine{}, meanwhile(t, q.Dir+"/a.md", c.during))
		got, err := e.Init(context.Background(), q, "a.md", c.title)
		var code api.Code
		var refusal *api.Refusal
		switch {
		case errors.As(err, &refusal):
			code = refusal.Code
		case err != nil:
			t.Fatal(err)
		case got.Results.Results[0].Error != nil:
			code = got.Results.Results[0].Error.Code
		}
		if code != c.code || !strings.HasSuffix(read(t, q.Dir+"/a.md"), c.want) {
			t.Errorf("%s: got %q and %q", name, code, read(t, q.Dir+"/a.md"))
		}
	}
}

// A scope that cannot be read refuses the command, since the ID could be one of
// its plans'.
func TestInitNeedsTheScopeThatIsNamed(t *testing.T) {
	t.Parallel()

	q := folder(t, nil)
	_, err := engine.Engine{}.Init(context.Background(), scope.Request{Dir: q.Dir, Folder: "nowhere"}, "a.md", "")
	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != api.CodeNoSuchPath {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(q.Dir + "/a.md"); err == nil {
		t.Error("the file was created")
	}
}

// atLock runs do once, when a write has the lock and has not read the file.
func atLock(do func()) files.Writer {
	done := false
	return files.Writer{
		Hook: func(s files.Step) {
			if s == files.StepLocked && !done {
				done = true
				do()
			}
		},
	}
}

// A file that init found, and that is gone when it has the lock, is not created
// again as an empty plan.
func TestInitDoesNotRecreateAFileThatIsGone(t *testing.T) {
	t.Parallel()

	for name, remove := range map[string]func(path string) error{
		"removed": os.Remove,
		"moved":   func(path string) error { return os.Rename(path, path+".old") },
	} {
		q := folder(t, map[string]string{"a.md": "# Mine\n"})
		e := engine.WithWriter(engine.Engine{}, atLock(func() {
			if err := remove(q.Dir + "/a.md"); err != nil {
				t.Error(err)
			}
		}))
		got, err := e.Init(context.Background(), q, "a.md", "")
		if err != nil {
			t.Fatal(err)
		}
		result := got.Results.Results[0]
		if result.OK || result.Error == nil || result.Error.Code != api.CodeNoSuchPath || result.Error.Path != "a.md" {
			t.Errorf("%s: got %+v %+v", name, result, result.Error)
		}
		if _, err := os.Stat(q.Dir + "/a.md"); err == nil {
			t.Errorf("%s: the file was created:\n%s", name, read(t, q.Dir+"/a.md"))
		}
	}
}
