package scope_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// planText is a plan with the ID that ends in the digit, and the front matter
// lines given after it.
func planText(digit, title string, lines ...string) string {
	front := append([]string{"---", "ratchet: 1", "plan: p-0000000" + digit}, lines...)
	return strings.Join(append(front, "---", "", "# "+title, ""), "\n")
}

// open opens the scope of a request made from dir.
func open(t *testing.T, q scope.Request) *scope.Listing {
	t.Helper()
	l, err := scope.Open(q)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// within returns the path within the scope of each plan that is in it.
func within(l *scope.Listing) []string {
	var paths []string
	for _, p := range l.Plans {
		if p.InScope {
			paths = append(paths, p.Within)
		}
	}
	return paths
}

func wantPlans(t *testing.T, l *scope.Listing, want ...string) {
	t.Helper()
	if got := within(l); !slices.Equal(got, want) {
		t.Errorf("got the plans %q, want %q", got, want)
	}
}

func refusedOpen(t *testing.T, q scope.Request, code api.Code, parts ...string) *api.Refusal {
	t.Helper()
	_, err := scope.Open(q)
	return refused(t, err, code, parts...)
}

func TestNoScope(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"bare/":             "",
		"none/ratchet.json": emptyWorkspace,
		"list/ratchet.json": `{"version": 1, "workspace": {"plans": []}}`,
	})
	for dir, fix := range map[string][]string{
		"bare": {"ratchet workspace init"},
		"none": {"ratchet workspace plans <folder>"},
		"list": {"ratchet workspace plans <folder>"},
	} {
		r := refusedOpen(
			t,
			scope.Request{Dir: filepath.Join(root, dir)},
			api.CodeNoScope,
			"--plan",
			"--dir",
			"ratchet.json",
		)
		if !slices.Equal(r.Fix, fix) {
			t.Errorf("%s: got the fix %q", dir, r.Fix)
		}
	}
	r := refusedOpen(t, scope.Request{Dir: root, Workspace: "none/ratchet.json"}, api.CodeNoScope)
	if want := []string{"ratchet workspace plans <folder> --workspace none/ratchet.json"}; !slices.Equal(r.Fix, want) {
		t.Errorf("got the fix %q", r.Fix)
	}
}

func TestTheFolderFlagWinsOverTheWorkspace(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-1/2")

	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "app"}}}`,
		"w/app/":         "",
		"w/plans/a.md":   planText("1", "A"),
		"other/b.md":     planText("2", "B"),
	})
	l := open(t, scope.Request{Dir: filepath.Join(root, "w")})
	wantPlans(t, l, "a.md")
	if l.Kind != scope.KindWorkspace {
		t.Errorf("got the kind %q", l.Kind)
	}
	l = open(t, scope.Request{Dir: filepath.Join(root, "w"), Folder: "../other"})
	wantPlans(t, l, "b.md")
	if l.Kind != scope.KindFolder || len(l.Plans) != 1 {
		t.Errorf("got the kind %q and %d plans", l.Kind, len(l.Plans))
	}
	// The repositories still come from the workspace file (DIS-5).
	if dir, err := l.Workspace.GateDir("app", "."); err != nil || dir != filepath.Join(root, "w/app") {
		t.Errorf("got %s, %v", dir, err)
	}
}

func TestThePlanFlag(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-1/3")
	testutil.Covers(t, "FMT-1/2")

	root := tree(t, map[string]string{
		"w/a.md":      planText("1", "A"),
		"w/sub/b.md":  planText("2", "B"),
		"w/todo.md":   "# List\n\n## Today\n\n- [ ] shop\n",
		"w/a b's.md":  "notes\n",
		"w/plans/":    "",
		"other/c.txt": planText("3", "C"),
	})
	dir := filepath.Join(root, "w")
	_ = refusedOpen(t, scope.Request{Dir: dir, Plan: "plans"}, api.CodeNoSuchPath, "--plan plans", "is a folder", "--dir")
	_ = refusedOpen(t, scope.Request{Dir: dir, Plan: "./gone.md"}, api.CodeNoSuchPath, "--plan ./gone.md", "there is no file")
	_ = refusedOpen(t, scope.Request{Dir: dir, Plan: "a.md/x"}, api.CodeNoSuchPath, "there is no file")
	r := refusedOpen(t, scope.Request{Dir: dir, Plan: "todo.md"}, api.CodeNotAPlan, "todo.md is not a plan")
	if want := []string{"ratchet plan init todo.md"}; !slices.Equal(r.Fix, want) {
		t.Errorf("got the fix %q", r.Fix)
	}
	r = refusedOpen(t, scope.Request{Dir: dir, Plan: "a b's.md"}, api.CodeNotAPlan)
	if want := []string{`ratchet plan init 'a b'\''s.md'`}; !slices.Equal(r.Fix, want) {
		t.Errorf("got the fix %q", r.Fix)
	}

	// The flag wins over --dir, and a file named directly needs no .md.
	l := open(t, scope.Request{Dir: dir, Plan: "../other/c.txt", Folder: "."})
	wantPlans(t, l, "c.txt")
	if l.Kind != scope.KindPlan {
		t.Errorf("got the kind %q", l.Kind)
	}
}

func TestAPlanNamedByTheFlagThatCannotBeRead(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"w/closed.md": planText("1", "A")})
	if err := syscall.Mkfifo(filepath.Join(root, "w/pipe.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "w")
	_ = refusedOpen(t, scope.Request{Dir: dir, Plan: "pipe.md"}, api.CodeIO, "not a regular file")
	deny(t, filepath.Join(root, "w/closed.md"), 0o600)
	_ = refusedOpen(t, scope.Request{Dir: dir, Plan: "closed.md"}, api.CodeIO, "closed.md", "permission denied")
}

func TestAFolderIsSearchedAtEveryDepth(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-2/1")
	testutil.Covers(t, "DIS-2/2")

	root := tree(t, map[string]string{
		"p/z.md":            planText("1", "Z"),
		"p/b/y.md":          planText("2", "Y"),
		"p/b/c/x.MD":        planText("3", "X"),
		"p/.git/hidden.md":  planText("4", "H"),
		"p/.cache/h.md":     planText("5", "H"),
		"p/b/.old/h.md":     planText("6", "H"),
		"p/done/w.md":       planText("7", "W"),
		"p/notes.txt":       planText("8", "N"),
		"p/b-2.md":          planText("9", "B"),
		"p/readme.md":       "# Read me\n",
		"p/folder.md/in.md": planText("a", "I"),
	})
	// A pipe is no file, and reading one would block.
	if err := syscall.Mkfifo(filepath.Join(root, "p/pipe.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A trailing slash changes nothing.
	for _, folder := range []string{"p", "p/", filepath.Join(root, "p") + "/"} {
		l := open(t, scope.Request{Dir: root, Folder: folder})
		wantPlans(t, l, "b-2.md", "b/c/x.MD", "b/y.md", "done/w.md", "folder.md/in.md", "z.md")
		if got := l.Plans[1]; got.File != filepath.Join(root, "p/b/c/x.MD") || got.Path != "p/b/c/x.MD" {
			t.Errorf("%s: got %s at %s", folder, got.Path, got.File)
		}
	}
}

func TestLinksInAFolderSearch(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-2/3")

	root := tree(t, map[string]string{
		"real/a.md":    planText("1", "A"),
		"real/sub/":    "",
		"outside/o.md": planText("2", "O"),
	})
	link(t, filepath.Join(root, "real"), filepath.Join(root, "linked"))
	link(t, "..", filepath.Join(root, "real/sub/parent"))
	link(t, filepath.Join(root, "outside"), filepath.Join(root, "real/out"))
	link(t, filepath.Join(root, "outside/o.md"), filepath.Join(root, "real/o.md"))
	link(t, "nowhere", filepath.Join(root, "real/.#a.md"))

	l := open(t, scope.Request{Dir: root, Folder: "linked"})
	wantPlans(t, l, "a.md")
	if l.Plans[0].File != filepath.Join(root, "real/a.md") {
		t.Errorf("got %s", l.Plans[0].File)
	}
}

func TestAMissingFolder(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-2/4")

	root := tree(t, map[string]string{
		"file":              "",
		"w/ratchet.json":    `{"version": 1, "workspace": {"plans": ["here", "gone"]}}`,
		"w/here/a.md":       planText("1", "A"),
		"v/ratchet.json":    `{"version": 1, "workspace": {"plans": ["../file"]}}`,
		"empty/x/readme.md": "notes\n",
	})
	_ = refusedOpen(t, scope.Request{Dir: root, Folder: "./missing"}, api.CodeNoSuchPath, "--dir ./missing", "there is no folder")
	_ = refusedOpen(t, scope.Request{Dir: root, Folder: "file"}, api.CodeNoSuchPath, "--dir file", "is not a folder")
	r := refusedOpen(
		t,
		scope.Request{Dir: filepath.Join(root, "w")},
		api.CodeNoSuchPath,
		filepath.Join(root, "w/ratchet.json")+":1: ",
		`"workspace.plans"`,
		`"gone"`,
		"there is no folder",
	)
	if r.Path != filepath.Join(root, "w/ratchet.json") || r.Line != 1 {
		t.Errorf("got %+v", r)
	}
	_ = refusedOpen(t, scope.Request{Dir: filepath.Join(root, "v")}, api.CodeNoSuchPath, `"../file"`, "is not a folder")

	// A folder with no plans is not an error.
	if l := open(t, scope.Request{Dir: root, Folder: "empty"}); len(l.Plans) != 0 {
		t.Errorf("got %d plans", len(l.Plans))
	}
}

func TestSomethingThatCannotBeReadRefusesTheSearch(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"d/a.md":        planText("1", "A", "depends_on: [p-00000002]"),
		"d/closed/b.md": planText("2", "B"),
		"f/closed.md":   planText("3", "C"),
		"e/.closed/":    "",
	})
	deny(t, filepath.Join(root, "d/closed"), 0o700)
	deny(t, filepath.Join(root, "f/closed.md"), 0o600)
	// A folder that is skipped is not read.
	deny(t, filepath.Join(root, "e/.closed"), 0o700)
	_ = refusedOpen(t, scope.Request{Dir: root, Folder: "d"}, api.CodeIO, filepath.Join(root, "d/closed")+": cannot be read")
	_ = refusedOpen(t, scope.Request{Dir: root, Folder: "f"}, api.CodeIO, filepath.Join(root, "f/closed.md")+": cannot be read")
	open(t, scope.Request{Dir: root, Folder: "e"})

	// Around a plan that --plan names, the rest is read only for its
	// dependencies, so it warns.
	l := open(t, scope.Request{Dir: root, Plan: "d/a.md"})
	wantPlans(t, l, "a.md")
	if len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], filepath.Join(root, "d/closed")) {
		t.Errorf("got the warnings %q", l.Warnings)
	}
}

func TestWhichFilesAFolderListingShows(t *testing.T) {
	t.Parallel()
	// plain.md has a heading and a checkbox and no front matter.
	testutil.Covers(t, "FMT-1/2")
	testutil.Covers(t, "FMT-1/3")
	testutil.Covers(t, "FMT-1/4")
	testutil.Covers(t, "FMT-1/5")
	testutil.Covers(t, "FMT-1/8")

	root := tree(t, map[string]string{
		"p/title.md":   "---\ntitle: notes\n---\n\n## Step\n\n- [ ] x\n",
		"p/date.md":    "---\ndate: 2026-01-01\nlang: en\n---\n",
		"p/nokey.md":   "---\nplan: p-1234abcd\n---\n",
		"p/typo.md":    "---\nratchett: 1\n---\n",
		"p/yaml.md":    "---\nratchet: 1\nplan: [\n---\n",
		"p/plain.md":   "## Step\n\n- [ ] x\n",
		"p/binary.md":  "\x00\x01\xff",
		"p/empty.md":   "",
		"p/bomplan.md": "\ufeff" + planText("1", "A"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	wantPlans(t, l, "bomplan.md", "nokey.md", "typo.md", "yaml.md")

	entries := l.Status()
	for i, want := range map[int]string{1: `no "ratchet" key`, 2: `did you mean "ratchet"`, 3: "not valid YAML"} {
		if i >= len(entries) || !slices.ContainsFunc(entries[i].Findings, func(f findingOf) bool {
			return f.Line > 0 && strings.Contains(f.Message, want)
		}) {
			t.Errorf("plan %d has no finding with %q", i, want)
		}
	}
}

func TestEachPlanIsReadOnce(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json":   `{"version": 1, "workspace": {"plans": ["plans", "plans/sub", "alias", "other"]}}`,
		"w/plans/sub/a.md": planText("1", "A"),
		"w/other/":         "",
	})
	link(t, "plans", filepath.Join(root, "w/alias"))
	if err := os.Link(filepath.Join(root, "w/plans/sub/a.md"), filepath.Join(root, "w/other/a.md")); err != nil {
		t.Fatal(err)
	}
	l := open(t, scope.Request{Dir: filepath.Join(root, "w")})
	// Listed once, under the first of its paths, and each is its name.
	wantPlans(t, l, "a.md")
	for _, name := range []string{"a.md", "sub/a.md"} {
		if _, err := l.Plan(name); err != nil {
			t.Error(err)
		}
	}
	for _, e := range l.Status() {
		if len(e.Findings) != 0 {
			t.Errorf("got the findings %+v", e.Findings)
		}
	}
}

func TestPlansOfSeveralFoldersAreInOrderOfTheirPaths(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["two", "one"]}}`,
		"w/one/a.md":     planText("1", "A"),
		"w/one/c.md":     planText("2", "C"),
		"w/two/b.md":     planText("3", "B"),
		"w/two/a.md":     planText("4", "A"),
	})
	l := open(t, scope.Request{Dir: filepath.Join(root, "w")})
	var got []string
	for _, p := range l.Plans {
		got = append(got, p.Path)
	}
	if want := []string{"one/a.md", "two/a.md", "two/b.md", "one/c.md"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// states returns the state of each dependency of the plan titled.
func states(t *testing.T, l *scope.Listing, title string) []string {
	t.Helper()
	for _, e := range l.Status() {
		if e.Plan.Title != title {
			continue
		}
		var got []string
		for _, d := range e.Dependencies {
			got = append(got, d.ID+" "+d.State.String()+" "+d.Title)
		}
		return got
	}
	t.Fatalf("no plan is titled %q", title)
	return nil
}

func TestDependenciesOfAPlanNamedByTheFlag(t *testing.T) {
	t.Parallel()

	const dependent = "depends_on: [p-00000002]"
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"]}}`,
		"w/plans/b.md":   planText("2", "B"),
		"w/plans/c.md":   planText("3", "C"),
		// A second checkout of the plan home.
		"w/copy/a.md":  planText("1", "A", dependent),
		"w/copy/c.md":  planText("3", "C copy", dependent),
		"alone/a.md":   planText("1", "A", dependent),
		"alone/x/b.md": planText("2", "B nearby"),
	})
	for _, test := range []struct {
		q     scope.Request
		title string
		want  []string
	}{
		// The workspace's folders give the dependencies.
		{
			q:     scope.Request{Dir: filepath.Join(root, "w"), Plan: "copy/a.md"},
			title: "A",
			want:  []string{"p-00000002 waiting B"},
		},
		// Without a workspace, the plan's own folder does.
		{
			q:     scope.Request{Dir: root, Plan: "alone/a.md"},
			title: "A",
			want:  []string{"p-00000002 waiting B nearby"},
		},
	} {
		l := open(t, test.q)
		wantPlans(t, l, "a.md")
		if got := states(t, l, test.title); !slices.Equal(got, test.want) {
			t.Errorf("%+v: got %q, want %q", test.q, got, test.want)
		}
	}

	// The plan the flag names stands for the one of its ID in the workspace.
	l := open(t, scope.Request{Dir: filepath.Join(root, "w"), Plan: "copy/c.md"})
	for i, e := range l.Status() {
		if l.Plans[i].InScope && (e.Err != nil || len(e.Findings) != 0 || e.Plan.Title != "C copy") {
			t.Errorf("got %v, %+v", e.Err, e.Findings)
		}
	}
	if len(l.Plans) != 2 {
		t.Errorf("got %d plans", len(l.Plans))
	}
}

func TestADependencyOnARenamedPlanResolves(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-8/1")

	root := tree(t, map[string]string{
		"p/a.md":                planText("1", "A", "depends_on: [p-00000002]"),
		"p/done/old/renamed.md": planText("2", "B"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	if got := states(t, l, "A"); !slices.Equal(got, []string{"p-00000002 waiting B"}) {
		t.Errorf("got %q", got)
	}
}

func TestADependencyWrittenAsANameIsAnsweredWithItsID(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ORD-8/2")
	testutil.Covers(t, "ENG-5/2")

	root := tree(t, map[string]string{
		"p/a.md":          planText("1", "A", "depends_on: [014, 081, x]"),
		"p/014-export.md": planText("2", "Export"),
		"p/081-import.md": planText("3", "Import"),
		"p/x-one.md":      planText("4", "One"),
		"p/x-two.md":      planText("5", "Two"),
	})
	l := open(t, scope.Request{Dir: root, Folder: "p"})
	entries := l.Status()
	i := slices.IndexFunc(l.Plans, func(p *scope.Found) bool { return p.Within == "a.md" })
	if i < 0 || i >= len(entries) {
		t.Fatalf("a.md is not among %d entries", len(entries))
	}
	var got []string
	for _, f := range entries[i].Findings {
		got = append(got, f.Message)
	}
	const prefix = `an item of "depends_on" has to be a plan ID, not `
	want := []string{
		prefix + `"014"; "014" names "Export", whose plan ID is p-00000002`,
		prefix + `"081"; "081" names "Import", whose plan ID is p-00000003`,
		// A name of two plans is not answered.
		prefix + `"x"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	// The plan's own errors say the same, and a second call adds nothing.
	for _, entries := range [][]status.Entry{entries, l.Status()} {
		if e := entries[i]; e.Plan.Errors[0].Message != want[0] || e.Findings[0].Message != want[0] {
			t.Errorf("got %q and %q", e.Plan.Errors[0].Message, e.Findings[0].Message)
		}
	}
}

func TestACopyOfAPlanIsReportedInBothFiles(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"p/a.md": planText("1", "A"), "p/b.md": planText("1", "A")})
	for _, e := range open(t, scope.Request{Dir: root, Folder: "p"}).Status() {
		if len(e.Findings) != 1 || e.Findings[0].Code != api.FindingCodeDuplicatePlanID {
			t.Errorf("%s: got %+v", e.Path, e.Findings)
		}
	}
}

func TestThePlanFlagThroughALink(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"]}}`,
		"w/plans/a.md":   planText("1", "A", "depends_on: [p-00000002]"),
		"w/plans/b.md":   planText("2", "B"),
	})
	link(t, "plans/a.md", filepath.Join(root, "w/current.md"))
	l := open(t, scope.Request{Dir: filepath.Join(root, "w"), Plan: "current.md"})
	// The one file is read once, under the name that was given.
	wantPlans(t, l, "current.md")
	if len(l.Plans) != 2 {
		t.Errorf("got %d plans", len(l.Plans))
	}
	for _, name := range []string{"current", "plans/a.md", "p-00000001"} {
		if found, err := l.Plan(name); err != nil || found.Path != "current.md" {
			t.Errorf("%q: %+v, %v", name, found, err)
		}
	}
	// A plan that is read only for its dependencies is not in the scope, so no
	// name reaches it and none is offered.
	for _, name := range []string{"b", "p-00000002"} {
		if items := refusedName(t, l, name, api.CodeNoMatch); len(items) != 0 {
			t.Errorf("%q: got the items %q", name, items)
		}
	}
	_ = refusedName(t, l, "plans/b.md", api.CodeNoMatch, "is outside the scope")

	// The links of the folder are resolved.
	link(t, "plans", filepath.Join(root, "w/alias"))
	l = open(t, scope.Request{Dir: filepath.Join(root, "w"), Plan: "alias/a.md"})
	for _, p := range l.Plans {
		if p.InScope && p.File != filepath.Join(root, "w/plans/a.md") {
			t.Errorf("got %s", p.File)
		}
	}
}

func TestAnUnreachableFolderAroundAPlanIsAWarning(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json":      `{"version": 1, "workspace": {"plans": ["closed/plans", "open"]}}`,
		"w/closed/plans/b.md": planText("2", "B"),
		"w/open/c.md":         planText("3", "C"),
		"w/a.md":              planText("1", "A", "depends_on: [p-00000002]"),
	})
	deny(t, filepath.Join(root, "w/closed"), 0o700)
	dir := filepath.Join(root, "w")
	_ = refusedOpen(t, scope.Request{Dir: dir}, api.CodeIO, filepath.Join(root, "w/closed/plans"))
	l := open(t, scope.Request{Dir: dir, Plan: "a.md"})
	wantPlans(t, l, "a.md")
	if len(l.Plans) != 2 || len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], filepath.Join(root, "w/closed/plans")) {
		t.Errorf("got %d plans and the warnings %q", len(l.Plans), l.Warnings)
	}
}

// A file that several paths lead to has each of them as a name, whatever the
// order of the folders (DIS-3).
func TestEveryPathToAPlanIsItsName(t *testing.T) {
	t.Parallel()

	orders := []string{
		`"plans/sub", "plans", "other"`,
		`"plans/sub", "other", "plans"`,
		`"plans", "plans/sub", "other"`,
		`"plans", "other", "plans/sub"`,
		`"other", "plans", "plans/sub"`,
		`"other", "plans/sub", "plans"`,
	}
	var first []string
	for _, order := range orders {
		root := tree(t, map[string]string{
			"ratchet.json":   `{"version": 1, "workspace": {"plans": [` + order + `]}}`,
			"plans/sub/a.md": planText("1", "A"),
			"plans/sub/b.md": planText("2", "B"),
			"other/sub/a.md": planText("3", "Other"),
		})
		l := open(t, scope.Request{Dir: root})
		got := within(l)
		for _, p := range l.Plans {
			got = append(got, p.Path, strings.TrimPrefix(l.Name(p), root))
		}
		if first == nil {
			first = got
		} else if !slices.Equal(got, first) {
			t.Errorf("%s: got %q, and %q in the first order", order, got, first)
		}
		// "sub/a" is below "plans" and below "other".
		if items := refusedName(t, l, "sub/a", api.CodeAmbiguous); len(items) != 2 {
			t.Errorf("%s: got the items %q", order, items)
		}
		// Each of these is one plan's, by one path or another.
		for name, file := range map[string]string{"sub/b": "plans/sub/b.md", "b": "plans/sub/b.md", "sub/b.md": "plans/sub/b.md"} {
			if got := named(t, l, root, name); got != file {
				t.Errorf("%s: %q gave %q", order, name, got)
			}
		}
		for _, p := range l.Plans {
			if found, err := l.Plan(l.Name(p)); err != nil || found != p {
				t.Errorf("%s: %q: %v", order, l.Name(p), err)
			}
		}
	}
}

func TestAHardLinkIsFoundByEachOfItsNames(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"d/x.md": planText("1", "X"), "d/sub/z.md": planText("2", "Z")})
	if err := os.Link(filepath.Join(root, "d/x.md"), filepath.Join(root, "d/z.md")); err != nil {
		t.Fatal(err)
	}
	l := open(t, scope.Request{Dir: root, Folder: "d"})
	wantPlans(t, l, "sub/z.md", "x.md")
	for _, name := range []string{"z", "z.md", "x", "x.md"} {
		if got := named(t, l, root, name); got != "d/x.md" {
			t.Errorf("%q gave %q", name, got)
		}
	}
}

// ORD-8's answer for a name is given from the plans that --plan's plan can
// depend on, which are not in the scope.
func TestADependencyNameUnderThePlanFlagIsAnswered(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"p/014-export.md": planText("1", "Export"),
		"p/a.md":          planText("2", "A", "depends_on: [014]"),
	})
	l := open(t, scope.Request{Dir: root, Plan: "p/a.md"})
	var messages []string
	for _, e := range l.Status() {
		for _, f := range e.Findings {
			messages = append(messages, f.Message)
		}
	}
	if !slices.ContainsFunc(messages, func(m string) bool { return strings.Contains(m, `"014" names "Export", whose plan ID is p-00000001`) }) {
		t.Errorf("got %q", messages)
	}
}

// Without a dependency to look for, --plan reads no other file, so a plan in a
// large folder does not cause a search of it.
func TestThePlanFlagSearchesOnlyForADependency(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a.md":        planText("1", "A"),
		"b.md":        planText("2", "B"),
		"closed/c.md": planText("3", "C"),
	})
	deny(t, filepath.Join(root, "closed"), 0o700)
	l := open(t, scope.Request{Dir: root, Plan: "a.md"})
	if len(l.Plans) != 1 || len(l.Warnings) != 0 {
		t.Errorf("got %d plans and the warnings %q", len(l.Plans), l.Warnings)
	}
}

func TestTheFixOfAFileThatIsNotAPlanKeepsTheWorkspace(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"ratchet.json": emptyWorkspace, "notes.md": "# Notes\n"})
	r := refusedOpen(t, scope.Request{Dir: root, Workspace: "ratchet.json", Plan: "notes.md"}, api.CodeNotAPlan)
	if want := []string{"ratchet plan init notes.md --workspace ratchet.json"}; !slices.Equal(r.Fix, want) {
		t.Errorf("got the fix %q", r.Fix)
	}
}

func TestAScopeFolderRemovedDuringTheSearch(t *testing.T) {
	t.Parallel()

	folder := filepath.Join(t.TempDir(), "gone")
	_ = refused(t, scope.WalkRemoved(folder), api.CodeIO, folder)
}

// A plan is named by another of its paths where the first is not its alone.
func TestAPlanIsNamedByAPathThatIsItsAlone(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"ratchet.json":   `{"version": 1, "workspace": {"plans": ["plans", "plans/sub", "other"]}}`,
		"plans/sub/a.md": planText("1", "A"),
		"other/a.md":     planText("2", "Other"),
	})
	l := open(t, scope.Request{Dir: root})
	var names []string
	for _, p := range l.Plans {
		names = append(names, l.Name(p))
	}
	// The plan below "other" has no path of its own.
	if want := []string{filepath.Join(root, "other/a.md"), "sub/a.md"}; !slices.Equal(names, want) {
		t.Errorf("got %q, want %q", names, want)
	}
}
