package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
)

func TestTheDetailViewSaysHowAnUnfinishedGateStands(t *testing.T) {
	t.Parallel()

	content := front("1", "repos: [app]", "gates: [make check]") + "# Export\n\n## Stream\n\n- [/] Stream the rows\n"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "../app"}, "logs": "../logs"}}`,
		"w/plans/a.md":   content,
		"app/.git/HEAD":  "",
	})
	path := filepath.Join(root, "logs/gates", planID("1"), "20260301T100000Z-"+stepID(t, content, "Stream")+"-aaaa.log")
	put(t, path, `{"started":"2026-03-01T10:00:00Z"}`+"\n")

	holds(t, root+"/w", []string{
		"  the gate that started at 2026-03-01T10:00:00Z was interrupted, log " + path + "\n",
	}, "list", "a")

	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	holds(t, root+"/w", []string{
		"  a gate has been running since 2026-03-01T10:00:00Z, log " + path + "\n",
	}, "list", "a")
	var document api.Detail
	decode(t, holds(t, root+"/w", nil, "list", "a", "--json"), &document)
	want := api.UnfinishedGate{State: "running", Started: "2026-03-01T10:00:00Z", Log: path}
	if got := document.Steps[0].UnfinishedGate; got == nil || *got != want {
		t.Errorf("unfinished %+v", got)
	}
}
