package engine_test

import (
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
	"github.com/noonat/ratchet/status"
)

// appendTo runs one append by an agent, which has to give one result.
func appendTo(t *testing.T, e engine.Engine, q scope.Request, command engine.Append) api.Result {
	t.Helper()
	command.Caller = engine.Caller{
		By: plan.RoleAgent,
	}
	changed, err := e.Append(t.Context(), q, command)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed.Results.Results) != 1 {
		t.Fatalf("got %+v", changed.Results)
	}
	return changed.Results.Results[0]
}

// Another program changes the files after the command has read them and before
// it has the lock. What the row is refused for is what they hold then (CON-3).
func TestAnAppendIsDecidedUnderTheLock(t *testing.T) {
	t.Parallel()

	body := "# A\n\n## S\n\n- [ ] a\n"
	content := text("1", "", body)
	step := stepID(content, 0)
	for name, c := range map[string]struct {
		command engine.Append
		// file is written with during once the lock is held.
		file   string
		during string
		code   api.Code
	}{
		"a park of the plan": {
			command: engine.Append{
				Event:  plan.EventBlock,
				Target: step,
				Reason: "r",
			},
			file:   "a.md",
			during: record(t, content, plan.Row{At: at(0), Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}),
			code:   api.CodeParked,
		},
		"a close of the step": {
			command: engine.Append{
				Event:  plan.EventBlock,
				Target: step,
				Reason: "r",
			},
			file: "a.md",
			during: record(t, content, plan.Row{
				At:     at(0),
				Event:  plan.EventClose,
				By:     plan.RoleRatchet,
				Step:   step,
				Title:  "S",
				Relied: []plan.Relied{},
				Trees:  map[string]*string{},
				Acks:   []string{},
			}),
			code: api.CodeStepClosed,
		},
		"a new title of the step": {
			command: engine.Append{
				Event:  plan.EventBlock,
				Target: step,
				Reason: "r",
			},
			file:   "a.md",
			during: strings.Replace(content, "## S", "## T", 1),
			code:   api.CodeIDChanged,
		},
		"another plan at the path": {
			command: engine.Append{
				Event:  plan.EventPark,
				Target: "a.md",
				Reason: "r",
			},
			file:   "a.md",
			during: text("2", "", body),
			code:   api.CodeIDChanged,
		},
		"a copy of the plan": {
			command: engine.Append{
				Event:  plan.EventPark,
				Target: "a.md",
				Reason: "r",
			},
			file:   "b.md",
			during: content,
			code:   api.CodeDuplicatePlanID,
		},
		"a copy of the plan, before a ready mark": {
			command: engine.Append{
				Event:  plan.EventReady,
				Target: "a.md",
			},
			file:   "b.md",
			during: content,
			code:   api.CodePlanHasFindings,
		},
	} {
		q := folder(t, map[string]string{"a.md": content})
		e := engine.WithWriter(engine.Engine{}, atLock(func() {
			if err := os.WriteFile(q.Dir+"/"+c.file, []byte(c.during), 0o644); err != nil {
				t.Error(err)
			}
		}))

		result := appendTo(t, e, q, c.command)

		if result.OK || result.Error == nil || result.Error.Code != c.code {
			t.Errorf("%s: %+v %+v", name, result, result.Error)
		}
		want := content
		if c.file == "a.md" {
			want = c.during
		}
		if got := read(t, q.Dir+"/a.md"); got != want {
			t.Errorf("%s: the plan was written:\n%s", name, got)
		}
	}
}

// The hashes of a ready row are those of the content that it is appended to.
func TestAReadyRowHashesWhatItIsWrittenOver(t *testing.T) {
	t.Parallel()

	content := text("1", "", "# A\n\n## S\n\n- [ ] a\n")
	edited := strings.Replace(content, "- [ ] a", "- [ ] a, reworded", 1)
	q := folder(t, map[string]string{"a.md": content})
	e := engine.WithWriter(engine.Engine{}, atLock(func() {
		if err := os.WriteFile(q.Dir+"/a.md", []byte(edited), 0o644); err != nil {
			t.Error(err)
		}
	}))

	result := appendTo(t, e, q, engine.Append{
		Event:  plan.EventReady,
		Target: "a.md",
	})

	hashes, err := status.Hash(plan.Parse([]byte(edited)))
	if err != nil {
		t.Fatal(err)
	}
	rows := plan.Parse([]byte(read(t, q.Dir+"/a.md"))).Rows
	if !result.OK || len(rows) != 1 || rows[0].Contract != hashes.Contract || rows[0].Text != hashes.Text {
		t.Errorf("got %+v %+v %+v", result, result.Error, rows)
	}
}

// A row that is in the file is never said not to have been written.
func TestAnAppendWhoseFolderIsNotFlushedSaysThatTheFileChanged(t *testing.T) {
	t.Parallel()

	content := text("1", "", "# A\n")
	q := folder(t, map[string]string{"a.md": content})
	e := engine.WithWriter(engine.Engine{}, files.Writer{Sync: folderFails})

	result := appendTo(t, e, q, engine.Append{
		Event:  plan.EventPark,
		Target: "a.md",
		Reason: "r",
	})

	refusal := result.Error
	if result.OK || result.After != nil || refusal == nil || refusal.Code != api.CodeIO ||
		!strings.HasPrefix(refusal.Message, "a.md: ") || !strings.Contains(refusal.Message, "was changed") ||
		strings.Contains(refusal.Message, "nothing was written") {
		t.Errorf("got %+v %+v", result, refusal)
	}
	if rows := plan.Parse([]byte(read(t, q.Dir+"/a.md"))).Rows; len(rows) != 1 {
		t.Errorf("got %+v", rows)
	}
}

func TestACanceledAppendSaysSo(t *testing.T) {
	t.Parallel()

	content := text("1", "", "# A\n")
	q := folder(t, map[string]string{"a.md": content})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	changed, err := (engine.Engine{}).Append(ctx, q, engine.Append{
		Event:  plan.EventPark,
		Target: "a.md",
		Reason: "r",
		Caller: engine.Caller{
			By: plan.RoleAgent,
		},
	})

	if changed != nil || !errors.Is(err, context.Canceled) || read(t, q.Dir+"/a.md") != content {
		t.Errorf("got %+v %v", changed, err)
	}
}

func TestAnAppendOfAnEventThatItDoesNotTake(t *testing.T) {
	t.Parallel()

	q := folder(t, map[string]string{"a.md": text("1", "", "# A\n")})
	for _, event := range []plan.Event{plan.EventClose, plan.EventStart, plan.EventAck, ""} {
		_, err := (engine.Engine{}).Append(t.Context(), q, engine.Append{
			Event:  event,
			Target: "a.md",
		})

		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != api.CodeUsage {
			t.Errorf("%q: %v", event, err)
		}
	}
}
