package status_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// No edit of a mark, the record, the priority or the version changes what a
// ready mark approved (STA-9). There is one version, so raising it changes
// nothing yet.
func TestEditsLeaveTheReadyHashes(t *testing.T) {
	t.Parallel()

	content, err := os.ReadFile(filepath.Join("..", "plan", "testdata", "edit", "worked.md"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := status.Hash(plan.Parse(content))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	edits := []plan.Edit{
		plan.SetPriority(plan.PriorityP0),
		plan.SetPriority(""),
		plan.RaiseVersion(1),
		plan.AppendRows(plan.Row{At: at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}),
	}
	for _, step := range plan.Parse(content).Steps() {
		for _, todo := range step.Todos {
			edits = append(
				edits,
				plan.StartTodo(todo.ID),
				plan.FinishTodo(todo.ID),
				plan.ResetTodo(todo.ID),
				plan.SkipTodo(todo.ID, "r", at, plan.RoleAgent, ""),
			)
		}
	}
	made := 0
	for i, edit := range edits {
		got, err := edit.Apply(content)
		if err != nil {
			continue
		}
		made++
		hashes, err := status.Hash(plan.Parse(got))
		if err != nil || hashes != want {
			t.Errorf("edit %d: %+v, %v", i, hashes, err)
		}
	}
	if made < 20 {
		t.Errorf("%d edits were made", made)
	}
}
