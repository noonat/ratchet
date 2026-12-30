package engine_test

import (
	"os"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/plan"
)

func TestRetargetedWriteChecksTheNewPlansRunLock(t *testing.T) {
	t.Parallel()
	body := text("1", "", "# Plan\n\n## First\n\n- [ ] Work\n")
	for _, action := range []string{"append", "override"} {
		t.Run(action, func(t *testing.T) {
			q := folder(t, map[string]string{"a.md": body})
			q.Folder, q.Plan = "", "a.md"
			from, to := q.Dir+"/a.md", q.Dir+"/copy/b.md"
			if err := os.Mkdir(q.Dir+"/copy", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(to, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			locks := engine.RunLocks{Dir: q.Dir + "/state"}
			release, err := locks.Acquire(t.Context(), to, os.Getpid(), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := release(); err != nil {
					t.Error(err)
				}
			})
			retargeted := false
			e := engine.WithWriter(engine.Engine{RunLocks: &locks}, files.Writer{
				Hook: func(step files.Step) {
					if step != files.StepWritten || retargeted {
						return
					}
					retargeted = true
					if err := os.Rename(from, from+".saved"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(to, from); err != nil {
						t.Fatal(err)
					}
				},
			})
			var refusal *api.Refusal
			if action == "append" {
				_, err := e.Append(t.Context(), q, engine.Append{
					Event: plan.EventPark, Target: "a.md", Reason: "later",
					Caller: engine.Caller{By: plan.RoleAgent},
				})
				if !errors.As(err, &refusal) || refusal.Code != api.CodeNotAllowed {
					t.Fatalf("append: %v", err)
				}
			} else {
				todo := plan.Parse([]byte(body)).Steps()[0].Todos[0].ID
				got, err := e.ChangeTodos(t.Context(), q, engine.TodoChange{
					Verb: engine.VerbStart, IDs: []string{todo}, OutOfOrder: true, Reason: "early",
					Caller: engine.Caller{By: plan.RoleUser},
				})
				if err != nil || len(got.Results.Results) != 1 {
					t.Fatalf("override: %+v, %v", got, err)
				}
				refusal = got.Results.Results[0].Error
				if refusal == nil || refusal.Code != api.CodeHeldByRun {
					t.Fatalf("override: %+v", refusal)
				}
			}
			if !retargeted {
				t.Fatal("write did not reach the retry")
			}
			for _, file := range []string{from + ".saved", to} {
				if content, err := os.ReadFile(file); err != nil || string(content) != body {
					t.Fatalf("%s was changed: %s (%v)", file, content, err)
				}
			}
		})
	}
}
