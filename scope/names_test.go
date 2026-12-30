package scope_test

import (
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// findingOf shortens a name that a test's function literal writes.
type findingOf = plan.Finding

// named returns the plan's file below root, and fails on a refusal.
func named(t *testing.T, l *scope.Listing, root, name string) string {
	t.Helper()
	found, err := l.Plan(name)
	if err != nil {
		t.Errorf("%q: %v", name, err)
		return ""
	}
	rel, err := filepath.Rel(root, found.File)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

// refusedName checks the refusal of a name, and returns the names of its items.
func refusedName(t *testing.T, l *scope.Listing, name string, code api.Code, parts ...string) []string {
	t.Helper()
	_, err := l.Plan(name)
	if err == nil {
		t.Errorf("%q was not refused", name)
		return nil
	}
	r := refused(t, err, code, parts...)
	var items []string
	for _, item := range r.Items {
		items = append(items, item.Path)
	}
	return items
}

func TestAPrefixNamesAPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-3/1")

	root := tree(t, map[string]string{
		"p/014-export.md":      planText("1", "Export"),
		"p/done/013-import.md": planText("2", "Import"),
		"p/my plan.md":         planText("3", "Spaces"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	for name, want := range map[string]string{
		"014":        "p/014-export.md",
		"013":        "p/done/013-import.md",
		"013-imp":    "p/done/013-import.md",
		"done/":      "p/done/013-import.md",
		"my":         "p/my plan.md",
		"my plan":    "p/my plan.md",
		"my plan.md": "p/my plan.md",
	} {
		if got := named(t, l, root, name); got != want {
			t.Errorf("%q: got %q", name, got)
		}
	}
}

func TestANameOfTwoPlansIsRefused(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-3/2")

	root := tree(t, map[string]string{
		"p/a/notes.md": planText("1", "A"),
		"p/b/notes.md": planText("2", "B"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	for _, name := range []string{"notes", "notes.md", "no"} {
		items := refusedName(t, l, name, api.CodeAmbiguous, "a/notes.md", "b/notes.md")
		if want := []string{"a/notes.md", "b/notes.md"}; !slices.Equal(items, want) {
			t.Errorf("%q: got the items %q", name, items)
		}
	}
	_, err := l.Plan("notes")
	r := refused(t, err, api.CodeAmbiguous)
	if want := []string{"ratchet list --dir p"}; !slices.Equal(r.Fix, want) || r.Items[0].ID != "p-00000001" || r.Items[0].Title != "A" {
		t.Errorf("got %+v", r)
	}
	if got := named(t, l, root, "a/notes"); got != "p/a/notes.md" {
		t.Errorf("got %q", got)
	}
}

func TestAPlanIDNamesItsPlan(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-3/3")

	root := tree(t, map[string]string{
		"p/deep/er/a.md":  planText("1", "A"),
		"p/p-00000001.md": planText("2", "Named like the other's ID"),
		"p/copy/x.md":     planText("3", "X"),
		"p/copy/y.md":     planText("3", "X"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	// The ID is tried before a path.
	for _, name := range []string{"p-00000001", "p-00000002"} {
		want := map[string]string{"p-00000001": "p/deep/er/a.md", "p-00000002": "p/p-00000001.md"}[name]
		if got := named(t, l, root, name); got != want {
			t.Errorf("%q: got %q", name, got)
		}
	}
	items := refusedName(t, l, "p-00000003", api.CodeDuplicatePlanID)
	if want := []string{"copy/x.md", "copy/y.md"}; !slices.Equal(items, want) {
		t.Errorf("got the items %q", items)
	}
}

func TestAnExactNameBeatsAPrefix(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-3/4")

	root := tree(t, map[string]string{
		"p/done/export.md": planText("1", "A"),
		"p/export-v2.md":   planText("2", "B"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	for _, name := range []string{"export", "export.md"} {
		if got := named(t, l, root, name); got != "p/done/export.md" {
			t.Errorf("%q: got %q", name, got)
		}
	}
}

func TestTheOrderOfNames(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":     `{"version": 1, "workspace": {"plans": ["p"]}}`,
		"p/a.md":           planText("1", "A"),
		"p/sub/a.md":       planText("2", "Sub A"),
		"p/sub/b.md":       planText("3", "Sub B"),
		"p/.hidden/h.md":   planText("4", "Hidden"),
		"here/sub/b.md":    planText("5", "Outside"),
		"here/b":           "not a plan\n",
		"here/.git/HEAD":   "",
		"here/only.md":     planText("6", "Outside only"),
		"here/notes":       "just notes\n",
		"here/sub/dir.md/": "",
	})
	link(t, filepath.Join(root, "p/sub/b.md"), filepath.Join(root, "here/link.md"))
	link(t, filepath.Join(root, "here/only.md"), filepath.Join(root, "p/inward.md"))
	// The working directory is inside a work tree one below the workspace.
	dir := filepath.Join(root, "here")
	l := open(t, scope.Request{Dir: dir})

	// A path within the scope is before one from the working directory.
	if got := named(t, l, root, "sub/b.md"); got != "p/sub/b.md" {
		t.Errorf("within the scope: got %q", got)
	}
	if got := named(t, l, root, "sub/b"); got != "p/sub/b.md" {
		t.Errorf("within the scope without .md: got %q", got)
	}
	// A path within the scope is before a file name.
	if got := named(t, l, root, "a"); got != "p/a.md" {
		t.Errorf("a path before a name: got %q", got)
	}
	// A path from the working directory can reach a plan of the scope by a
	// link, by "..", and by its full path.
	for _, name := range []string{"link.md", "../p/sub/b.md", "./../p/sub/b.md", filepath.Join(root, "p/sub/b.md")} {
		if got := named(t, l, root, name); got != "p/sub/b.md" {
			t.Errorf("%q: got %q", name, got)
		}
	}
	// A file is a match of its kind, so it is before a file name and a prefix.
	_ = refusedName(t, l, "b", api.CodeNotAPlan, "b is not a plan")
	_ = refusedName(t, l, "notes", api.CodeNotAPlan)
	_, err := l.Plan("notes")
	if r := refused(t, err, api.CodeNotAPlan); !slices.Equal(r.Fix, []string{"ratchet plan init notes"}) {
		t.Errorf("got the fix %q", r.Fix)
	}
	_ = refusedName(t, l, "only.md", api.CodeNoMatch, "is outside the scope")
	_ = refusedName(t, l, "../p/.hidden/h.md", api.CodeNoMatch, "which a folder search passes over")
	// A folder is not a file, so it does not stop the search.
	_ = refusedName(t, l, "sub", api.CodeAmbiguous, "sub/a.md", "sub/b.md")
}

func TestANameWithNoMatch(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"w/ratchet.json":          `{"version": 1, "workspace": {"plans": ["p q"]}}`,
		"w/p q/Export.md":         planText("1", "Export"),
		"w/outside/x-export-x.md": planText("2", "Outside"),
	}
	for _, c := range "abcdef" {
		files["w/p q/x-report-"+string(c)+".md"] = planText("a", "R")
	}
	root := tree(t, files)
	dir := filepath.Join(root, "w")
	l := open(t, scope.Request{Dir: dir, Workspace: "ratchet.json"})

	// Names keep their case, and the near paths do not need it.
	items := refusedName(t, l, "export", api.CodeNoMatch, `"export"`, "Export.md")
	if want := []string{"Export.md"}; !slices.Equal(items, want) {
		t.Errorf("got the items %q", items)
	}
	items = refusedName(t, l, "report", api.CodeNoMatch)
	want := []string{"x-report-a.md", "x-report-b.md", "x-report-c.md", "x-report-d.md", "x-report-e.md"}
	if !slices.Equal(items, want) {
		t.Errorf("got the items %q", items)
	}
	_, err := l.Plan("nothing")
	r := refused(t, err, api.CodeNoMatch)
	if want := []string{"ratchet list --workspace ratchet.json"}; !slices.Equal(r.Fix, want) || len(r.Items) != 0 {
		t.Errorf("got %+v", r)
	}
	// An empty name is a prefix of every path, and matches none.
	for _, name := range []string{"", "Export.md/", "x-report-a.md/", strings.Repeat("a", 5000)} {
		if items := refusedName(t, l, name, api.CodeNoMatch); len(items) != 0 {
			t.Errorf("%.20q: got the items %q", name, items)
		}
	}
	_ = refusedName(t, l, "a\x00b", api.CodeIO)
	if items := refusedName(t, l, "EXPORT", api.CodeNoMatch); !slices.Equal(items, []string{"Export.md"}) {
		t.Errorf("got the items %q", items)
	}
}

func TestAFileNamedThatIsNotAPlan(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"-notes": "notes\n", "p/a.md": planText("1", "A")})
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	_, err := l.Plan("-notes")
	if r := refused(t, err, api.CodeNotAPlan); !slices.Equal(r.Fix, []string{"ratchet plan init ./-notes --dir p"}) {
		t.Errorf("got %q", r.Fix)
	}
	// plan init cannot make a plan of what is not a regular file.
	for _, name := range []string{"pipe", "/dev/null"} {
		_, err := l.Plan(name)
		if r := refused(t, err, api.CodeIO, "it is not a regular file"); len(r.Fix) != 0 {
			t.Errorf("%s: got the fix %q", name, r.Fix)
		}
	}
}

func TestThePrintedNameFindsThePlan(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":        `{"version": 1, "workspace": {"plans": ["one", "two", "three"]}}`,
		"one/a.md":            planText("1", "A"),
		"two/a.md":            planText("2", "A too"),
		"two/b.md":            planText("3", "B"),
		"three/-flag.md":      planText("4", "Flag"),
		"three/p-00000001":    "",
		"three/c/c.md":        planText("5", "C"),
		"three/p-00000003":    "",
		"three/p-00000009.md": planText("6", "Looks like an ID"),
	})
	l := open(t, scope.Request{Dir: root})
	var names []string
	for _, p := range l.Plans {
		name := l.Name(p)
		names = append(names, name)
		if strings.HasPrefix(name, "-") {
			t.Errorf("%q reads as a flag", name)
		}
		got, err := l.Plan(name)
		if err != nil || got != p {
			t.Errorf("%q does not name %s: %v", name, p.Path, err)
		}
	}
	want := []string{
		filepath.Join(root, "three/-flag.md"),
		filepath.Join(root, "one/a.md"),
		filepath.Join(root, "two/a.md"),
		"b.md",
		"c/c.md",
		"p-00000009.md",
	}
	if !slices.Equal(names, want) {
		t.Errorf("got %q\nwant %q", names, want)
	}
}

func TestPrintedCommandsCarryTheScopeFlags(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w s/ratchet.json": emptyWorkspace,
		"plans/a.md":       planText("1", "A"),
	})
	for _, test := range []struct {
		q     scope.Request
		flags string
	}{
		{
			q:     scope.Request{Folder: "plans", Workspace: "w s/ratchet.json"},
			flags: " --dir plans --workspace 'w s/ratchet.json'",
		},
		{
			q:     scope.Request{Plan: "plans/a.md", Folder: "plans", Workspace: "w s/ratchet.json"},
			flags: " --plan plans/a.md --workspace 'w s/ratchet.json'",
		},
	} {
		test.q.Dir = root
		l := open(t, test.q)
		_, err := l.Plan("zzz")
		if r := refused(t, err, api.CodeNoMatch); !slices.Equal(r.Fix, []string{"ratchet list" + test.flags}) {
			t.Errorf("got %q", r.Fix)
		}
		_, err = l.Workspace.GateDir("web", ".")
		if r := refused(t, err, api.CodeUnmappedRepo); !slices.Equal(r.Fix, []string{"ratchet workspace map web <dir>" + test.flags}) {
			t.Errorf("got %q", r.Fix)
		}
	}
}

// A file in a scope folder is not left out for being outside it.
func TestWhyAPlanInAScopeFolderIsNotInTheScope(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"d/a.md":         planText("1", "A"),
		"d/n.txt":        planText("2", "N"),
		"d/.cache/c.md":  planText("3", "C"),
		"elsewhere/e.md": planText("4", "E"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "d"})
	_ = refusedName(t, l, "d/n.txt", api.CodeNoMatch, "d/n.txt is not in the scope: a folder search reads only files whose names end in .md")
	_ = refusedName(t, l, "d/.cache/c.md", api.CodeNoMatch, `a folder whose name starts with ".", which a folder search passes over`)
	_ = refusedName(t, l, "elsewhere/e.md", api.CodeNoMatch, "is outside the scope")
}

// An exact path comes before one that only matches without .md (DIS-3).
func TestAnExactPathBeatsOneWithoutItsEnding(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"d/y.md": planText("1", "Y"), "d/y.md.md": planText("2", "YY"),
		"d/s/z.md": planText("3", "Z"), "d/s/z.md.md": planText("4", "ZZ"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "d"})
	for name, file := range map[string]string{
		"y.md": "d/y.md", "y": "d/y.md", "y.md.md": "d/y.md.md",
		"z.md": "d/s/z.md", "s/z.md": "d/s/z.md",
	} {
		if got := named(t, l, root, name); got != file {
			t.Errorf("%q gave %q", name, got)
		}
	}
}
