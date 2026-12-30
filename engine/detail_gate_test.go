package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

const unfinishedPlanID = "p-0123abcd"

// logged is a workspace with a logs folder and one plan of one step, which has a
// gate command and a todo in progress.
type logged struct {
	t    *testing.T
	root string
	step string
}

func newLogged(t *testing.T) *logged {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content := "---\nratchet: 1\nplan: " + unfinishedPlanID + "\nrepos: [app]\n---\n\n# Export\n\n" +
		"## Stream\n\n```ratchet\ngates: [make check]\n```\n\n- [/] Stream the rows\n"
	w := &logged{
		t:    t,
		root: root,
		step: plan.Parse([]byte(content)).Steps()[0].ID,
	}
	w.put("ratchet.json", `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}, "logs": "logs"}}`)
	w.put("plans/a.md", content)
	w.put("app/main", "1")
	return w
}

func (w *logged) put(name, content string) string {
	w.t.Helper()
	path := filepath.Join(w.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return path
}

// log writes a gate log of the step, started at the time of the name, and
// returns its path.
func (w *logged) log(at, suffix, rest string) string {
	w.t.Helper()
	started := at[0:4] + "-" + at[4:6] + "-" + at[6:8] + "T" + at[9:11] + ":" + at[11:13] + ":" + at[13:15] + "Z"
	return w.put(
		"logs/gates/"+unfinishedPlanID+"/"+at+"-"+w.step+"-"+suffix+".log",
		`{"plan":"`+unfinishedPlanID+`","started":"`+started+`"}`+"\n"+rest,
	)
}

// running takes the lock that a gate holds for as long as it runs.
func (w *logged) running(path string) (end func()) {
	w.t.Helper()
	file, err := os.Open(path)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = file.Close() })
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		w.t.Fatal(err)
	}
	return func() { _ = file.Close() }
}

func (w *logged) detail() *engine.Detail {
	w.t.Helper()
	d, err := engine.Engine{}.Detail(scope.Request{Dir: w.root}, "a")
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

func (w *logged) wantUnfinished(want *api.UnfinishedGate) {
	w.t.Helper()
	d := w.detail()
	got := d.Steps[0].UnfinishedGate
	if got == nil && want == nil {
		return
	}
	if got == nil || want == nil || *got != *want {
		w.t.Errorf("unfinished %+v, want %+v", got, want)
	}
}

const finished = "0.001 1 out ok\n" + `{"gates":[]}` + "\n"

func TestTheDetailViewShowsAGateThatHasNotFinished(t *testing.T) {
	t.Parallel()

	w := newLogged(t)
	w.wantUnfinished(nil)
	path := w.log("20260301T100000Z", "aaaa", "0.001 1 out one\n")
	end := w.running(path)
	w.wantUnfinished(&api.UnfinishedGate{
		State:   "running",
		Started: "2026-03-01T10:00:00Z",
		Log:     path,
	})
	end()
	w.wantUnfinished(&api.UnfinishedGate{
		State:   "interrupted",
		Started: "2026-03-01T10:00:00Z",
		Log:     path,
	})
}

// Only the newest log of the step says how its gate stands.
func TestWhichLogTheDetailViewReads(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		logs func(w *logged) (want string)
	}{
		"a later gate finished": {
			logs: func(w *logged) string {
				w.log("20260301T100000Z", "ffff", "")
				w.log("20260301T100001Z", "aaaa", finished)
				return ""
			},
		},
		"a later gate was interrupted": {
			logs: func(w *logged) string {
				w.log("20260301T100000Z", "ffff", finished)
				return w.log("20260301T100001Z", "aaaa", "")
			},
		},
		"another step's": {
			logs: func(w *logged) string {
				w.put("logs/gates/"+unfinishedPlanID+"/20260301T100000Z-s-ffffff-aaaa.log", `{"started":"2026-03-01T10:00:00Z"}`+"\n")
				return ""
			},
		},
		"files that are not Ratchet's": {
			logs: func(w *logged) string {
				path := w.log("20260301T100000Z", "aaaa", "")
				w.put("logs/gates/"+unfinishedPlanID+"/20260301T100001Z-"+w.step+"-aaaa.log.bak", "x\n")
				if err := os.Symlink(path, filepath.Join(filepath.Dir(path), "20260301T100002Z-"+w.step+"-aaaa.log")); err != nil {
					w.t.Fatal(err)
				}
				return path
			},
		},
		"a log with no first line yet": {
			logs: func(w *logged) string {
				path := w.log("20260301T100000Z", "aaaa", "")
				w.put("logs/gates/"+unfinishedPlanID+"/20260301T100001Z-"+w.step+"-aaaa.log", "")
				return path
			},
		},
		// Of two that started in one second, the one that runs is shown.
		"two in one second": {
			logs: func(w *logged) string {
				path := w.log("20260301T100000Z", "aaaa", "")
				w.running(path)
				w.log("20260301T100000Z", "ffff", finished)
				return path
			},
		},
		"a last line longer than a read": {
			logs: func(w *logged) string {
				w.log("20260301T100000Z", "aaaa", `{"gates":[{"command":"`+strings.Repeat("x", 300_000)+`"}]}`+"\n")
				return ""
			},
		},
		"a long line of output last": {
			logs: func(w *logged) string {
				return w.log("20260301T100000Z", "aaaa", "0.001 1 out "+strings.Repeat("x", 300_000)+"\n")
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newLogged(t)
			want := tt.logs(w)
			got := w.detail().Steps[0].UnfinishedGate
			switch {
			case want == "" && got != nil:
				t.Errorf("unfinished %+v", got)
			case want != "" && (got == nil || got.Log != want):
				t.Errorf("unfinished %+v, want the log %s", got, want)
			}
		})
	}
}

// An interrupted gate is of interest while the step is being worked. A running
// one is shown whatever the step is.
func TestAnInterruptedGateIsShownForAWorkingStep(t *testing.T) {
	t.Parallel()

	w := newLogged(t)
	content, err := os.ReadFile(filepath.Join(w.root, "plans/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	w.put("plans/a.md", strings.Replace(string(content), "- [/]", "- [ ]", 1))
	path := w.log("20260301T100000Z", "aaaa", "")
	if status := w.detail().Steps[0].Status; status != "open" {
		t.Fatal(status)
	}
	w.wantUnfinished(nil)
	w.running(path)
	w.wantUnfinished(&api.UnfinishedGate{
		State:   "running",
		Started: "2026-03-01T10:00:00Z",
		Log:     path,
	})
}

// A link in the logs folder is not read through, as it is not written through.
func TestTheDetailViewDoesNotReadThroughALink(t *testing.T) {
	t.Parallel()

	w := newLogged(t)
	path := w.log("20260301T100000Z", "aaaa", "")
	plans := filepath.Dir(path)
	moved := filepath.Join(w.root, "logs", "other")
	if err := os.Rename(plans, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, plans); err != nil {
		t.Fatal(err)
	}
	d := w.detail()
	if d.Steps[0].UnfinishedGate != nil || len(d.Notices) != 0 {
		t.Errorf("unfinished %+v, notices %q", d.Steps[0].UnfinishedGate, d.Notices)
	}
}

func TestALogThatCannotBeReadIsNoticed(t *testing.T) {
	t.Parallel()

	if os.Getuid() == 0 {
		t.Skip("root can read a file with no read permission")
	}
	w := newLogged(t)
	path := w.log("20260301T100000Z", "aaaa", "")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	d := w.detail()
	if d.Steps[0].UnfinishedGate != nil || !slices.ContainsFunc(d.Notices, func(n string) bool { return strings.Contains(n, path) }) {
		t.Errorf("unfinished %+v, notices %q", d.Steps[0].UnfinishedGate, d.Notices)
	}
}
