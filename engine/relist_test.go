package engine_test

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// Which plans there are is read again under the lock, so a copy or a rename
// that arrives during the wait is seen.
func TestTheScopeIsListedAgainUnderTheLock(t *testing.T) {
	t.Parallel()

	closed := func(content string) string {
		step := plan.Parse([]byte(content)).Steps()[0]
		row, err := (plan.Row{
			At: at(0), Event: plan.EventClose, By: plan.RoleRatchet, Step: step.ID, Title: step.Title,
			Relied: []plan.Relied{}, Trees: map[string]*string{}, Acks: []string{},
		}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		return content + "\n## Record\n\n```ratchet-record\n" + row + "\n```\n"
	}
	dependency := closed(text("2", "", "# D\n\n## S\n\n- [x] d\n"))
	target := text("1", "depends_on: [p-22222222]\n", "# A\n\n## One\n\n- [ ] a\n")
	id := plan.Parse([]byte(target)).Steps()[0].Todos[0].ID
	for name, c := range map[string]struct {
		do    func(dir string) error
		code  api.Code
		holds string
	}{
		"a copy of the dependency": {
			do:    func(dir string) error { return os.WriteFile(dir+"/d2.md", []byte(dependency), 0o644) },
			code:  api.CodeWaiting,
			holds: "d2.md",
		},
		"a copy of the plan": {
			do:    func(dir string) error { return os.WriteFile(dir+"/a2.md", []byte(target), 0o644) },
			code:  api.CodeDuplicatePlanID,
			holds: "a2.md",
		},
		"the dependency renamed": {
			do:    func(dir string) error { return os.Rename(dir+"/d.md", dir+"/e.md") },
			code:  "",
			holds: "",
		},
	} {
		q := folder(t, map[string]string{"a.md": target, "d.md": dependency})
		e := engine.WithWriter(engine.Engine{}, atLock(func() {
			if err := c.do(q.Dir); err != nil {
				t.Error(err)
			}
		}))
		got, err := e.ChangeTodos(context.Background(), q, engine.TodoChange{Verb: engine.VerbStart, IDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		result := got.Results.Results[0]
		switch {
		case c.code == "":
			if !result.OK {
				t.Errorf("%s: got %+v", name, result.Error)
			}
		case result.OK || result.Error.Code != c.code || !strings.Contains(result.Error.Message, c.holds) ||
			read(t, q.Dir+"/a.md") != target:
			t.Errorf("%s: got %+v %+v", name, result, result.Error)
		}
	}
}

// The run is asked about the plan's file, whatever the command calls the plan.
func TestARunIsAskedAboutTheFile(t *testing.T) {
	t.Parallel()

	body := text("1", "", "# A\n\n## One\n\n```ratchet\nacks: [looked]\n```\n\n- [x] a\n\n## Two\n\n- [ ] z\n")
	q := folder(t, map[string]string{"a.md": body})
	var asked []string
	e := engine.Engine{
		Run: func(file string) (*api.Run, error) {
			asked = append(asked, file)
			return nil, nil
		},
	}
	// The step has no checked row, so the refusal asks only where acks would be
	// named.
	row := plan.Row{
		At: at(0), Event: plan.EventChecked, By: plan.RoleRatchet, Relied: []plan.Relied{}, Trees: map[string]*string{},
	}
	first := plan.Parse([]byte(body)).Steps()[0]
	row.Step, row.Title = first.ID, first.Title
	line, err := row.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q.Dir+"/a.md", []byte(body+"\n## Record\n\n```ratchet-record\n"+line+"\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = e.ChangeTodos(context.Background(), q, engine.TodoChange{
		Verb: engine.VerbStart, IDs: []string{plan.Parse([]byte(body)).Steps()[1].Todos[0].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) == 0 || slices.ContainsFunc(asked, func(file string) bool { return file != q.Dir+"/a.md" }) {
		t.Errorf("got %q", asked)
	}
}

// committed is a workspace of a plan of one step and two todos, whose
// repositories are fakes with a commit.
func committed(t *testing.T, repos ...string) (q scope.Request, body string, fake *gitfake.Fake) {
	t.Helper()
	body = text("1", "repos: [r0]\n", "# A\n\n## One\n\n- [ ] a\n- [ ] b\n")
	mapped := make([]string, len(repos))
	for i, repo := range repos {
		mapped[i] = strconv.Quote(repo) + ": " + strconv.Quote(repo)
	}
	q = folder(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"repos": {` + strings.Join(mapped, ", ") + `}}}`,
		"a.md":         body,
	})
	fake = gitfake.New(t)
	for _, repo := range repos {
		if err := os.Mkdir(q.Dir+"/"+repo, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(q.Dir+"/"+repo+"/f", []byte(repo+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fake.Init(q.Dir + "/" + repo)
		fake.Stage(q.Dir+"/"+repo, "f")
		fake.CommitAll(q.Dir + "/" + repo)
	}
	return q, body, fake
}

// hooked runs a function before each fingerprint.
type hooked struct {
	git.Git
	before func()
}

func (h hooked) Fingerprint(ctx context.Context, root string, o git.FingerprintOptions) (string, error) {
	h.before()
	return h.Git.Fingerprint(ctx, root, o)
}

// A repository added to the plan while git runs is in the start row, which is
// written once for the step.
func TestARepositoryAddedWhileGitRuns(t *testing.T) {
	t.Parallel()

	repos := []string{"r0", "r1", "r2", "r3", "r4", "r5", "r6", "r7"}
	for name, c := range map[string]struct {
		// adds is how many fingerprints add a repository to the plan.
		adds int
		null []string
	}{
		"once": {
			adds: 1,
			null: nil,
		},
		"twice": {
			adds: 2,
			null: nil,
		},
		"at every turn": {
			adds: len(repos),
			null: []string{"r3"},
		},
	} {
		q, body, fake := committed(t, repos...)
		calls := 0
		g := hooked{
			Git: fake,
			before: func() {
				calls++
				if calls > c.adds || calls >= len(repos) {
					return
				}
				listed := "repos: [" + strings.Join(repos[:calls+1], ", ") + "]"
				changed := strings.Replace(body, "repos: [r0]", listed, 1)
				if err := os.WriteFile(q.Dir+"/a.md", []byte(changed), 0o644); err != nil {
					t.Error(err)
				}
			},
		}
		e := engine.Engine{Git: func() (git.Git, error) { return g, nil }}
		got, err := e.ChangeTodos(context.Background(), q, engine.TodoChange{
			Verb: engine.VerbStart, IDs: []string{plan.Parse([]byte(body)).Steps()[0].Todos[0].ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		result := got.Results.Results[0]
		written := plan.Parse([]byte(read(t, q.Dir+"/a.md")))
		if !result.OK || len(written.Rows) != 1 {
			t.Errorf("%s: got %+v %+v", name, result.Error, written.Rows)
			continue
		}
		trees := written.Rows[0].Trees
		var null []string
		for _, repo := range written.Repos {
			tree, named := trees[repo]
			if !named {
				t.Errorf("%s: the row lacks %s of %q", name, repo, written.Repos)
			}
			if tree == nil {
				null = append(null, repo)
			}
		}
		if len(trees) != len(written.Repos) || !slices.Equal(null, c.null) ||
			strings.Count(strings.Join(result.Notes, "\n"), "no fingerprint of ") != len(c.null) {
			t.Errorf("%s: got %d trees, null %q and the notes %q", name, len(trees), null, result.Notes)
		}
	}
}

// An interrupted start fails for each item that it would have changed, and
// says the state of one with nothing to change.
func TestAnInterruptedStartSaysWhatEachItemIs(t *testing.T) {
	t.Parallel()

	q, body, _ := committed(t, "r0")
	body = strings.Replace(body, "- [ ] a", "- [/] a", 1)
	if err := os.WriteFile(q.Dir+"/a.md", []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := engine.Engine{
		Git: func() (git.Git, error) {
			cancel()
			return nil, ctx.Err()
		},
	}
	todos := plan.Parse([]byte(body)).Steps()[0].Todos
	got, err := e.ChangeTodos(ctx, q, engine.TodoChange{Verb: engine.VerbStart, IDs: []string{todos[0].ID, todos[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	going, open := got.Results.Results[0], got.Results.Results[1]
	if !going.OK || going.After == nil || going.After.State != "in-progress" {
		t.Errorf("got %+v %+v", going, going.Error)
	}
	if open.OK || open.After != nil || open.Error == nil || open.Error.Code != api.CodeIO {
		t.Errorf("got %+v %+v", open, open.Error)
	}
	if read(t, q.Dir+"/a.md") != body {
		t.Errorf("the plan was written:\n%s", read(t, q.Dir+"/a.md"))
	}
}

func TestTextThatARowCannotHold(t *testing.T) {
	t.Parallel()

	body := text("1", "", "# A\n\n## One\n\n- [ ] a\n")
	q := folder(t, map[string]string{"a.md": body})
	id := plan.Parse([]byte(body)).Steps()[0].Todos[0].ID
	for name, change := range map[string]engine.TodoChange{
		"the reason": {
			Verb:   engine.VerbSkip,
			IDs:    []string{id},
			Reason: "caf\xe9",
		},
		"--via": {
			Verb:   engine.VerbSkip,
			IDs:    []string{id},
			Reason: "x",
			Caller: engine.Caller{Via: "caf\xe9"},
		},
	} {
		_, err := engine.Engine{}.ChangeTodos(context.Background(), q, change)
		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != api.CodeUsage || !strings.Contains(refusal.Message, name) ||
			!strings.Contains(refusal.Message, "UTF-8") || read(t, q.Dir+"/a.md") != body {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
