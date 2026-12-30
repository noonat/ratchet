package cli

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// source returns a file of testdata.
func source(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func content(t *testing.T, path string) string {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// snapshot is every file, folder and link below root, with what it holds.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			found[path] = "folder"
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			found[path] = "link to " + target
			return err
		default:
			read, err := os.ReadFile(path)
			found[path] = string(read)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// refuses runs a command that has to exit with the code, print the parts on
// standard error and leave every file as it was.
func refuses(t *testing.T, root string, code int, parts []string, args ...string) {
	t.Helper()
	before := snapshot(t, root)
	fails(t, root, code, parts, args...)
	after := snapshot(t, root)
	for path, was := range before {
		if after[path] != was {
			t.Errorf("ratchet %q changed %s:\n%s", args, path, after[path])
		}
	}
	if len(after) != len(before) {
		t.Errorf("ratchet %q left %d files, and there were %d", args, len(after), len(before))
	}
}

// inited runs plan init, which has to succeed, and returns its one result.
func inited(t *testing.T, dir string, args ...string) api.Result {
	t.Helper()
	var document api.Results
	decode(t, holds(t, dir, nil, append([]string{"plan", "init", "--json"}, args...)...), &document)
	if len(document.Results) != 1 || !document.Results[0].OK {
		t.Fatalf("got %+v", document)
	}
	return document.Results[0]
}

var newID = regexp.MustCompile(`^p-[0-9a-f]{8}$`)

func TestInitCreatesAPlanThatTheListingShows(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"ratchet.json": workspaceOfPlans, "plans/": ""})
	got := inited(t, root, "plans/export.md", "--title", "Export invoices as *CSV*")
	if !newID.MatchString(got.PlanID) || got.ID != "plans/export.md" || got.Kind != api.ItemKindPlan ||
		got.Plan != "export.md" || got.Notes != nil || got.After == nil ||
		*got.After != (api.ItemState{Approval: "draft", Work: "not started"}) {
		t.Errorf("got %+v %+v", got, got.After)
	}
	want := "---\nratchet: 1\nplan: " + got.PlanID + "\n---\n\n# Export invoices as *CSV*\n"
	if read := content(t, root+"/plans/export.md"); read != want {
		t.Errorf("got %q, want %q", read, want)
	}
	holds(t, root, []string{"export.md  Export invoices as CSV  draft"}, "list")

	// Without a title, the file holds the front matter alone.
	got = inited(t, root, "plans/bare.md")
	want = "---\nratchet: 1\nplan: " + got.PlanID + "\n---\n"
	if read := content(t, root+"/plans/bare.md"); read != want {
		t.Errorf("got %q, want %q", read, want)
	}
	holds(t, root, []string{`"path":"bare.md"`}, "list", "--json")
}

func TestInitAddsOnlyTheKeys(t *testing.T) {
	t.Parallel()

	document := source(t, "document.md")
	for name, c := range map[string]struct {
		before string
		start  string
		rest   string
	}{
		"a document": {
			before: document,
			start:  "---\nratchet: 1\nplan: ID\n---\n\n",
			rest:   document,
		},
		"CRLF": {
			before: "# T\r\ntext",
			start:  "---\r\nratchet: 1\r\nplan: ID\r\n---\r\n\r\n",
			rest:   "# T\r\ntext",
		},
		"a byte order mark": {
			before: "\ufeff# T\n",
			start:  "\ufeff---\nratchet: 1\nplan: ID\n---\n\n",
			rest:   "# T\n",
		},
		"an empty file": {
			before: "",
			start:  "---\nratchet: 1\nplan: ID\n---\n",
			rest:   "",
		},
		"a ratchet key": {
			before: source(t, "notes.md"),
			start:  "---\nratchet: 1\nplan: ID\n",
			rest:   strings.TrimPrefix(source(t, "notes.md"), "---\nratchet: 1\n"),
		},
		"a first line that is a break": {
			before: "---\n\ntext\n",
			start:  "---\nratchet: 1\nplan: ID\n---\n\n",
			rest:   "---\n\ntext\n",
		},
	} {
		root := tree(t, map[string]string{"a.md": c.before})
		got := inited(t, root, "a.md", "--dir", ".")
		want := strings.Replace(c.start, "ID", got.PlanID, 1) + c.rest
		if read := content(t, root+"/a.md"); read != want {
			t.Errorf("%s: got %q, want %q", name, read, want)
		}
		if got.Notes != nil {
			t.Errorf("%s: got the notes %q", name, got.Notes)
		}
	}
}

// The command that adds an ID refuses a file that has one.
func TestInitRefusesAFileWithAnID(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ID-1/3")

	root := tree(t, map[string]string{
		"a.md":     front("1") + "# A\n",
		"empty.md": "---\nratchet: 1\nplan:\n---\n",
		"bad.md":   "---\nratchet: 1\nplan: mine\n---\n",
	})
	refuses(t, root, 1, []string{"a.md", `has a "plan" key already, with p-11111111`}, "plan", "init", "a.md", "--dir", ".")
	refuses(t, root, 1, []string{`has a "plan" key already`}, "plan", "init", "empty.md")
	refuses(t, root, 1, []string{`has a "plan" key already`}, "plan", "init", "bad.md")

	got := command(root, "plan", "init", "a.md", "--json")
	var document api.Results
	decode(t, got.stdout, &document)
	if got.code != 1 || got.stderr != "" || len(document.Results) != 1 {
		t.Fatalf("got %d %q %+v", got.code, got.stderr, document)
	}
	result := document.Results[0]
	if result.OK || result.After != nil || result.PlanID != "" || result.Error == nil || result.Error.Path != "a.md" ||
		result.Error.Code != api.CodeHasID || result.Error.Items[0].ID != "p-11111111" || result.Plan != root+"/a.md" {
		t.Errorf("got %+v %+v", result, result.Error)
	}
}

// A result names the plan the same way whether or not it was refused, also from
// a working directory that a link leads to, and a failed write says its path
// once.
func TestWhatAResultCallsThePlan(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"w/ratchet.json": workspaceOfPlans, "w/plans/": "", "w/plans/ro.md": "# A\n"})
	link(t, "w", root+"/l")
	if err := os.Chmod(root+"/w/plans/ro.md", 0o444); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root + "/w", root + "/l"} {
		made := inited(t, dir, "plans/a"+filepath.Base(dir)+".md")
		var again api.Results
		decode(t, command(dir, "plan", "init", "plans/a"+filepath.Base(dir)+".md", "--json").stdout, &again)
		refused := again.Results[0]
		if made.Plan != "a"+filepath.Base(dir)+".md" || refused.Plan != made.Plan ||
			refused.Error.Path != "plans/"+made.Plan {
			t.Errorf("got %q, %q and %q", made.Plan, refused.Plan, refused.Error.Path)
		}
		got := command(dir, "plan", "init", "plans/ro.md")
		if got.code != 1 || strings.Count(got.stderr, "ro.md") != 1 {
			t.Errorf("got %d %q", got.code, got.stderr)
		}
	}
	// One that no listing holds is named by its absolute path.
	put(t, root+"/w/b.md", front("5"))
	var outside api.Results
	decode(t, command(root+"/w", "plan", "init", "b.md", "--json").stdout, &outside)
	if outside.Results[0].Plan != root+"/w/b.md" || outside.Results[0].Error.Path != "b.md" {
		t.Errorf("got %+v %+v", outside.Results[0], outside.Results[0].Error)
	}
}

// Two files with one ID are refused, with the way to fix the copy, and those
// edits and plan init give it an ID of its own.
func TestACopiedPlan(t *testing.T) {
	t.Parallel()

	original := front("1") + "# A\n\n" + steps("x")
	original = recorded(t, original, closed("Step 1"))
	root := tree(t, map[string]string{"a.md": original, "b.md": original})
	holds(t, root, []string{"a.md has the plan ID p-11111111 too", "b.md has the plan ID p-11111111 too"}, "list", "--dir", ".")
	for _, name := range []string{"a.md", "b.md"} {
		refuses(t, root, 1, []string{"has the plan ID p-11111111 too", "delete the plan key"}, "plan", "init", name, "--dir", ".")
		holds(t, root, nil, "list", "--dir", ".")
	}
	got := command(root, "plan", "init", "b.md", "--dir", ".", "--json")
	var document api.Results
	decode(t, got.stdout, &document)
	if got.code != 1 || document.Results[0].Error.Code != api.CodeDuplicatePlanID {
		t.Errorf("got %d %s", got.code, got.stdout)
	}

	// The edits that the refusal gives.
	copied, _, _ := strings.Cut(original, "## Record")
	copied = strings.NewReplacer("plan: p-11111111\n", "", "[x]", "[ ]").Replace(copied)
	put(t, root+"/b.md", copied)
	result := inited(t, root, "b.md", "--dir", ".")
	if result.PlanID == "p-11111111" || result.After.Approval != "draft" {
		t.Errorf("got %+v", result)
	}
	out := holds(t, root, []string{"a.md  A  finished", "b.md  A  draft"}, "list", "--dir", ".", "--all")
	if strings.Contains(out, "cannot be read") {
		t.Errorf("got:\n%s", out)
	}
}

func TestInitOfACopyFromOutsideTheScope(t *testing.T) {
	t.Parallel()

	plan := front("1") + "# A\n"
	root := tree(t, map[string]string{"p/a.md": plan, "p/b.md": plan, "elsewhere/a.md": plan})
	refuses(t, root, 1, []string{`has a "plan" key already`}, "plan", "init", "elsewhere/a.md", "--dir", "p")
}

// The scope of --plan is the one file, whatever else is read for its
// dependencies, and what could not be read there is a warning.
func TestInitBesideThePlanOfTheScope(t *testing.T) {
	t.Parallel()

	copied := front("2") + "# B\n"
	root := tree(t, map[string]string{
		"p/main.md": front("1", "depends_on: [p-22222222]") + "# A\n",
		"p/b.md":    copied, "p/c.md": copied, "p/locked/": "",
	})
	refuses(t, root, 1, []string{`has a "plan" key already`}, "plan", "init", "p/b.md", "--plan", "p/main.md")

	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	if err := os.Chmod(root+"/p/locked", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root+"/p/locked", 0o755) })
	got := command(root, "plan", "init", "p/new.md", "--plan", "p/main.md")
	if got.code != 0 || !strings.Contains(got.stdout, "does not show it: it is outside the scope") ||
		!strings.HasPrefix(got.stderr, "warning: ") {
		t.Errorf("got %+v", got)
	}
}

// Each note gives every reason that the plan is not listed, and after what it
// says to do, the plan is listed.
func TestInitSaysWhyTheListingWillNotShowAPlan(t *testing.T) {
	t.Parallel()

	const (
		outside = "it is outside the scope"
		dotted  = `it is under a folder whose name starts with "."`
		named   = "its name does not end in .md"
		rename  = "rename it so that its name ends in .md"
		move    = `move it out of the folder whose name starts with "."`
		noScope = "there is no scope"
	)
	for _, c := range []struct {
		dir   string
		path  string
		scope []string
		note  string
		// moved is where the file is after what the note says, and list the
		// arguments of the list command that then shows it.
		moved string
		list  []string
	}{
		{
			dir:   "w",
			path:  "elsewhere/a.md",
			scope: nil,
			note:  "ratchet list does not show it: " + outside + "; give --dir elsewhere",
			moved: "elsewhere/a.md",
			list:  []string{"--dir", "elsewhere"},
		},
		{
			dir:   "w",
			path:  "plans/.hid/a.md",
			scope: nil,
			note:  "ratchet list does not show it: " + dotted + "; " + move,
			moved: "plans/a.md",
			list:  nil,
		},
		{
			dir:   "w",
			path:  "plans/t.txt",
			scope: nil,
			note:  "ratchet list does not show it: " + named + "; " + rename,
			moved: "plans/t.md",
			list:  nil,
		},
		{
			dir:   "w",
			path:  "plans/.hid/t.txt",
			scope: nil,
			note:  "ratchet list does not show it: " + dotted + ", and " + named + "; " + move + ", and " + rename,
			moved: "plans/t.md",
			list:  nil,
		},
		{
			dir:   "w",
			path:  "elsewhere/t.txt",
			scope: nil,
			note:  "ratchet list does not show it: " + outside + ", and " + named + "; " + rename + ", and give --dir elsewhere",
			moved: "elsewhere/t.md",
			list:  []string{"--dir", "elsewhere"},
		},
		{
			dir:   "w",
			path:  "elsewhere/c.md",
			scope: []string{"--dir", "plans"},
			note:  "ratchet list --dir plans does not show it: " + outside + "; give --dir elsewhere",
			moved: "elsewhere/c.md",
			list:  []string{"--dir", "elsewhere"},
		},
		{
			dir:   "w",
			path:  "elsewhere/d.md",
			scope: []string{"--plan", "plans/other.md"},
			note:  "ratchet list --plan plans/other.md does not show it: " + outside + "; use --dir elsewhere in place of --plan",
			moved: "elsewhere/d.md",
			list:  []string{"--dir", "elsewhere"},
		},
		{
			dir:   "none",
			path:  "a.md",
			scope: nil,
			note:  "ratchet list does not show it: " + noScope + "; give --dir .",
			moved: "a.md",
			list:  []string{"--dir", "."},
		},
		{
			dir:   "none",
			path:  "t.txt",
			scope: nil,
			note:  "ratchet list does not show it: " + noScope + ", and " + named + "; " + rename + ", and give --dir .",
			moved: "t.md",
			list:  []string{"--dir", "."},
		},
		{
			dir:   "none",
			path:  ".hid/a.md",
			scope: nil,
			note:  "ratchet list does not show it: " + noScope + "; give --dir .hid",
			moved: ".hid/a.md",
			list:  []string{"--dir", ".hid"},
		},
		{
			dir:   "bare",
			path:  "a.md",
			scope: nil,
			note:  "ratchet list does not show it: " + noScope + ", because ROOT/bare/ratchet.json lists no folder of plans; give --dir .",
			moved: "a.md",
			list:  []string{"--dir", "."},
		},
	} {
		root := tree(t, map[string]string{
			"w/ratchet.json": workspaceOfPlans, "w/plans/": "", "w/plans/.hid/": "", "w/elsewhere/": "",
			"w/plans/other.md": front("3") + "# Other\n", "none/.hid/": "",
			"bare/ratchet.json": `{"version": 1, "workspace": {}}`,
		})
		dir := root + "/" + c.dir
		if strings.HasSuffix(c.path, ".txt") {
			put(t, dir+"/"+c.path, "# T\n")
		}
		got := inited(t, dir, append([]string{c.path}, c.scope...)...)
		want := strings.ReplaceAll(c.note, "ROOT", root)
		if len(got.Notes) != 1 || got.Notes[0] != want || got.Plan != dir+"/"+c.path {
			t.Errorf("%s %s: got %q and %q, want %q", c.dir, c.path, got.Notes, got.Plan, want)
			continue
		}
		if c.moved != c.path {
			if err := os.Rename(dir+"/"+c.path, dir+"/"+c.moved); err != nil {
				t.Fatal(err)
			}
		}
		holds(t, dir, []string{got.PlanID}, append([]string{"list", "--all", "--json"}, c.list...)...)
	}

	root := tree(t, map[string]string{"a.md": "", "ratchet.json": `{"version": 1, "workspace": {"plans": ["p"]}}`, "p/": ""})
	holds(t, root, []string{"note: ratchet list does not show it: it is outside the scope; give --dir .\n"}, "plan", "init", "a.md")
}

// A settings file is not made a plan, which would leave it unreadable as what
// it was.
func TestInitRefusesASettingsFile(t *testing.T) {
	t.Parallel()

	const settings = `{"version": 1, "workspace": {"plans": ["plans"]}}`
	root := tree(t, map[string]string{
		"ratchet.json": settings, "plans/": "", "other/ratchet.json": "", "named.json": settings, "named.md": settings,
	})
	link(t, "../ratchet.json", root+"/plans/settings.md")
	link(t, "../named.json", root+"/plans/linked.md")
	for _, args := range [][]string{
		{"ratchet.json"},
		{"other/ratchet.json"},
		{"other/new/ratchet.json"},
		{"plans/settings.md"},
		{"named.json", "--workspace", "named.json"},
		{"plans/linked.md", "--workspace", "named.json"},
		{"named.md", "--workspace", "named.md", "--dir", "plans"},
	} {
		if args[0] == "other/new/ratchet.json" {
			if err := os.Mkdir(root+"/other/new", 0o755); err != nil {
				t.Fatal(err)
			}
		}
		refuses(t, root, 2, []string{"is a settings file of Ratchet"}, append([]string{"plan", "init"}, args...)...)
	}
}

// The duplicate is reported first, since correcting the file would not make
// either copy workable.
func TestInitOfACopyWithAnError(t *testing.T) {
	t.Parallel()

	plan := front("1", "bogus: 1") + "# A\n"
	root := tree(t, map[string]string{"a.md": plan, "b.md": plan})
	refuses(t, root, 1, []string{"has the plan ID p-11111111 too", "delete the plan key"}, "plan", "init", "a.md", "--dir", ".")
	got := command(root, "plan", "init", "a.md", "--dir", ".")
	if strings.Contains(got.stderr, "run plan init again") || strings.Contains(got.stderr, "bogus") {
		t.Errorf("got %q", got.stderr)
	}
}

// Two items that would get one ID are named by their lines: the ID would be
// computed from a plan ID that is not written.
func TestInitNamesNoIDThatIsNotWritten(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"twice.md": "# T\n\n## S\n\n- [ ] same\n- [ ] same\n"})
	refuses(t, root, 1, []string{"line 6: the items at lines 5 and 6"}, "plan", "init", "twice.md")
	got := command(root, "plan", "init", "twice.md")
	if regexp.MustCompile(`[st]-[0-9a-f]{6}`).MatchString(got.stderr) {
		t.Errorf("got %q", got.stderr)
	}
}

func TestInitKeepsATitleThatEndsInHashes(t *testing.T) {
	t.Parallel()

	root := tree(t, nil)
	for i, title := range []string{"Learn C #", "Learn C ##  ", "Count # of # #", "C#", "Tab\t#"} {
		name := fmt.Sprintf("%d.md", i)
		inited(t, root, name, "--title", title)
		want := strings.Join(strings.Fields(title), " ")
		if p := plan.Parse([]byte(content(t, root+"/"+name))); p.Title != want {
			t.Errorf("got %q for %q:\n%s", p.Title, title, content(t, root+"/"+name))
		}
	}
}

func TestInitFollowsALink(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"plans/": "", "real/a.md": "# A\n"})
	link(t, "../real/a.md", root+"/plans/a.md")
	got := inited(t, root, "plans/a.md", "--dir", "plans")
	if !strings.HasPrefix(content(t, root+"/real/a.md"), "---\nratchet: 1\n") {
		t.Errorf("the target was not changed")
	}
	if info, err := os.Lstat(root + "/plans/a.md"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v", err)
	}
	// The listing follows no link inside a folder.
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "outside the scope") {
		t.Errorf("got %+v", got)
	}

	link(t, "nothing.md", root+"/plans/dangling.md")
	refuses(t, root, 1, []string{"link to a file that is not there"}, "plan", "init", "plans/dangling.md")
	put(t, root+"/real/code.go", "package a\n")
	link(t, "code.go", root+"/real/new.md")
	got = inited(t, root, "real/new.md", "--dir", "real")
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "end in .md") {
		t.Errorf("got %+v", got)
	}
}

func TestWhatInitRefuses(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"document.md": "# A\n",
		"other.md":    source(t, "other_tool.md"),
		"fence.md":    source(t, "open_fence.md"),
		"unclosed.md": "---\nratchet: 1\n\n# A\n",
		"folder.md/":  "",
		"file":        "",
		"empty.md":    "",
		"keys.md":     "---\nbogus: 1\nratchet: 1\n---\n",
		"twice.md":    "# T\n\n## S\n\n- [ ] same\n- [ ] same\n",
	})
	for _, c := range []struct {
		args  []string
		code  int
		parts []string
	}{
		{
			args:  []string{"folder.md"},
			code:  1,
			parts: []string{"is a folder"},
		},
		{
			args:  []string{"new.md/"},
			code:  1,
			parts: []string{"names a folder"},
		},
		{
			args:  []string{"missing/a.md"},
			code:  1,
			parts: []string{"there is no folder"},
		},
		{
			args:  []string{"file/a.md"},
			code:  1,
			parts: []string{"file/a.md"},
		},
		{
			args:  []string{"new.txt"},
			code:  2,
			parts: []string{"ends in .md", "fix: ratchet --help"},
		},
		{
			args:  []string{"new"},
			code:  2,
			parts: []string{"ends in .md"},
		},
		{
			args:  []string{"document.md", "--title", "B"},
			code:  2,
			parts: []string{"--title", "is there already"},
		},
		{
			args:  []string{"new.md", "--title", "A\n## Step\n\n- [ ] x"},
			code:  2,
			parts: []string{"--title", "one line"},
		},
		{
			args:  []string{"new.md", "--title", "A\rB"},
			code:  2,
			parts: []string{"one line"},
		},
		{
			args:  []string{"new.md", "--title", "   "},
			code:  2,
			parts: []string{"--title"},
		},
		{
			args:  []string{"new.md", "--title", "#"},
			code:  2,
			parts: []string{"--title"},
		},
		{
			args:  []string{"new.md", "--title", "<b></b>"},
			code:  2,
			parts: []string{"no text"},
		},
		{
			args:  []string{"empty.md", "--title", "B"},
			code:  2,
			parts: []string{"is there already"},
		},
		{
			args:  []string{"new.md", "--title", "\xff"},
			code:  2,
			parts: []string{"--title cannot be the text of a heading"},
		},
		{
			args:  []string{""},
			code:  2,
			parts: []string{"empty"},
		},
		{
			args:  []string{},
			code:  2,
			parts: []string{"plan init needs a path"},
		},
		{
			args:  []string{"a.md", "b.md"},
			code:  2,
			parts: []string{`unexpected argument "b.md"`},
		},
	} {
		refuses(t, root, c.code, c.parts, append([]string{"plan", "init"}, c.args...)...)
	}

	// The lines are those of the file as it is, not as it would have been.
	refuses(t, root, 1, []string{"would not be a readable plan", "other.md", "line 2: ", "title", "correct the file and run plan init again"}, "plan", "init", "other.md")
	refuses(t, root, 1, []string{"line 7: "}, "plan", "init", "fence.md")
	got := command(root, "plan", "init", "other.md", "--json")
	var document api.Results
	decode(t, got.stdout, &document)
	refusal := document.Results[0].Error
	if got.code != 1 || refusal.Code != api.CodeUnreadablePlan || refusal.Line != 2 || refusal.Fix != nil {
		t.Errorf("got %d %+v", got.code, refusal)
	}
	refuses(t, root, 1, []string{"front matter is not closed"}, "plan", "init", "unclosed.md")
	// A line above the new keys keeps its number, and each line that a message
	// names is counted as the file has it.
	refuses(t, root, 1, []string{"keys.md:2: ", `unknown key "bogus"`}, "plan", "init", "keys.md")
	refuses(t, root, 1, []string{"twice.md:6: ", "line 6: the items at lines 5 and 6 both"}, "plan", "init", "twice.md")

	got = command(root, "plan", "init", "folder.md", "--json")
	if got.code != 1 || !strings.Contains(got.stdout, `{"error":{"code":"no-such-path",`) {
		t.Errorf("got %d %s", got.code, got.stdout)
	}
}

func TestInitRefusesAFileThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a.md": "# A\n"})
	if err := os.Chmod(root+"/a.md", 0o444); err != nil {
		t.Fatal(err)
	}
	refuses(t, root, 1, []string{"read-only"}, "plan", "init", "a.md")
	got := command(root, "plan", "init", "a.md", "--json")
	var document api.Results
	decode(t, got.stdout, &document)
	if got.code != 1 || document.Results[0].Error.Code != api.CodeIO {
		t.Errorf("got %d %s", got.code, got.stdout)
	}
}

// The fix that a command prints for a file that is no plan makes it one.
func TestTheNotAPlanFixWorks(t *testing.T) {
	t.Parallel()

	for _, scoped := range [][]string{{"--dir", "."}, {"--plan", "a b.md"}} {
		root := tree(t, map[string]string{"a b.md": "# A\n"})
		args := append([]string{"log", "a b.md"}, scoped...)
		fails(t, root, 1, []string{"is not a plan"}, args...)
		_, fix, found := strings.Cut(command(root, args...).stderr, "fix: ratchet plan init ")
		if !found {
			t.Fatal("no fix")
		}
		words := []string{"a b.md"}
		if rest, ok := strings.CutPrefix(strings.TrimSpace(fix), "'a b.md'"); ok {
			words = append(words, strings.Fields(rest)...)
		}
		inited(t, root, words...)
		holds(t, root, []string{"A\n"}, "list", "a b.md", "--dir", ".")
	}
}

// Two processes' worth of commands at once: one makes the plan and the others
// are told that it has an ID.
func TestInitsAtOnce(t *testing.T) {
	t.Parallel()

	root := tree(t, nil)
	results := make([]ran, 8)
	done := make(chan int)
	for i := range results {
		go func() {
			results[i] = command(root, "plan", "init", "a.md")
			done <- i
		}()
	}
	for range results {
		<-done
	}
	won := 0
	for _, r := range results {
		switch {
		case r.code == 0:
			won++
		case !strings.Contains(r.stderr, `has a "plan" key already`):
			t.Errorf("got %d %q", r.code, r.stderr)
		}
	}
	read := content(t, root+"/a.md")
	if p := plan.Parse([]byte(read)); won != 1 || !p.IsPlan || len(p.Errors) > 0 || bytes.Count([]byte(read), []byte("plan: ")) != 1 {
		t.Errorf("%d won:\n%s", won, read)
	}
}

func TestTheCommandsOfPlan(t *testing.T) {
	t.Parallel()

	root := tree(t, nil)
	for _, c := range []struct {
		args []string
		want string
	}{
		{
			args: []string{"plan"},
			want: `"plan" needs a command after it: init`,
		},
		{
			args: []string{"plan", "bogus", "a.md"},
			want: `unknown command "plan bogus"`,
		},
		{
			args: []string{"plan", "--json", "init", "a.md"},
			want: `the flag "--json" comes before the end of the command`,
		},
		{
			args: []string{"--json", "plan", "init", "a.md"},
			want: `comes before the command`,
		},
		{
			args: []string{"plan", "init", "--bogus", "a.md"},
			want: `unknown flag "--bogus"`,
		},
		{
			args: []string{"list", "--title", "x"},
			want: `unknown flag "--title"`,
		},
	} {
		got := command(root, c.args...)
		if got.code != 2 || !strings.Contains(strings.ReplaceAll(got.stderr+got.stdout, `\"`, `"`), c.want) {
			t.Errorf("ratchet %q = %d %q %q, want %q", c.args, got.code, got.stdout, got.stderr, c.want)
		}
	}
	for _, args := range [][]string{{"--help"}, {"plan", "--help"}, {"plan", "init", "--help"}} {
		holds(t, root, []string{"ratchet plan init <path>", "--title <text>", "--dir <folder>"}, args...)
	}
	if got := command(root, "plan", "--help").stdout; strings.Contains(got, "ratchet list") {
		t.Errorf("got:\n%s", got)
	}
}

func TestAFolderWithNoPlansSaysHowToMakeOne(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-2/5")

	root := tree(t, map[string]string{"p/note.md": "# A note\n"})
	prints(t, root, "0 open\n\nin progress: none\n\n"+
		"no plans in the scope; make a file a plan with: ratchet plan init <path> --dir p\n", "list", "--dir", "p")
	var parts []string
	for _, line := range strings.Split(command(root, "list", "--dir", "p").stdout, "\n") {
		if _, rest, found := strings.Cut(line, "with: ratchet "); found {
			parts = strings.Fields(strings.Replace(rest, "<path>", "p/note.md", 1))
		}
	}
	if !slices.Equal(parts, []string{"plan", "init", "p/note.md", "--dir", "p"}) {
		t.Fatalf("got %q", parts)
	}
	holds(t, root, nil, parts...)
	holds(t, root, []string{"1 open", "note.md  A note"}, "list", "--dir", "p")

	// A scope whose plans are all finished has plans.
	done := tree(t, map[string]string{"a.md": recorded(t, front("7")+"# Old\n\n"+steps("x"), closed("Step 1"))})
	if got := holds(t, done, []string{"1 finished"}, "list", "--dir", "."); strings.Contains(got, "no plans") {
		t.Errorf("got:\n%s", got)
	}
}
