package scope_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// gateWorkspace is a workspace that maps api and gone, with links in api.
func gateWorkspace(t *testing.T) (*scope.Workspace, string) {
	t.Helper()
	root := tree(t, map[string]string{
		"w/ratchet.json":  `{"version": 1, "workspace": {"repos": {"api": "api", "gone": "gone", "file": "note"}}}`,
		"w/note":          "",
		"w/api/sub/deep/": "",
		"w/api/note":      "",
		"w/api/..dots/":   "",
		"w/api-2/":        "",
		"w/web/":          "",
	})
	repo := filepath.Join(root, "w/api")
	link(t, filepath.Join(root, "w/web"), filepath.Join(repo, "out"))
	link(t, "../api-2", filepath.Join(repo, "beside"))
	link(t, "..", filepath.Join(repo, "up"))
	link(t, filepath.Join(repo, "sub"), filepath.Join(repo, "in"))
	link(t, "sub", filepath.Join(repo, "near"))
	link(t, filepath.Join(root, "w/web/later"), filepath.Join(repo, "dangling"))
	link(t, "loop", filepath.Join(repo, "loop"))
	link(t, "sub/deep", filepath.Join(repo, "deeplink"))
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w")})
	if err != nil {
		t.Fatal(err)
	}
	return w, repo
}

func TestAGateDirectoryStaysInItsRepository(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-6/3")

	w, repo := gateWorkspace(t)
	for dir, want := range map[string]string{
		"":       ".",
		".":      ".",
		"sub":    "sub",
		"./sub/": "sub",
		"sub/..": ".",
		// ".." goes up from where the link leads.
		"deeplink/..":   "sub",
		"..dots":        "..dots",
		"in":            "sub",
		"near":          "sub",
		"build":         "build",
		"in/build/more": "sub/build/more",
		// A path below a file is not there.
		"note/x": "note/x",
	} {
		got, err := w.GateDir("api", dir)
		if err != nil {
			t.Errorf("%q: %v", dir, err)
		} else if got != filepath.Join(repo, want) {
			t.Errorf("%q: got %s", dir, got)
		}
	}

	for dir, part := range map[string]string{
		"..":     "leads outside the repository",
		"../web": "leads outside the repository",
		// What follows the ".." is not there.
		"../later":          "leads outside the repository",
		"sub/../../later/x": "leads outside the repository",
		"sub/../..":         "leads outside the repository",
		"/tmp":              "leads outside the repository",
		repo:                "leads outside the repository",
		"out":               "leads outside the repository",
		"out/build":         "leads outside the repository",
		"beside":            "leads outside the repository",
		"up":                "leads outside the repository",
		// A link that leaves is refused, though what follows comes back.
		"up/api/sub":   "leads outside the repository",
		"out/..":       "leads outside the repository",
		"out/../build": "leads outside the repository",
		// What ".." leaves is not there, so where it leads cannot be known.
		"nothere/../out": "not there",
		"note/..":        "not there",
		"dangling":       "following the link " + filepath.Join(repo, "dangling"),
		"dangling/x":     "following the link ",
		"loop":           "following the link ",
	} {
		_, err := w.GateDir("api", dir)
		r := refused(t, err, api.CodeUnmappedRepo, `a gate of "api" cannot run in "`+dir+`" below `+repo, part)
		if r.Path != w.Path {
			t.Errorf("%q: the path %q", dir, r.Path)
		}
	}

	// The plan's parser refuses one that leaves by its text.
	p := plan.Parse([]byte("---\nratchet: 1\nrepos: [api]\ngates: [{run: make, dir: ../web}]\n---\n"))
	if !slices.ContainsFunc(p.Errors, func(e plan.Problem) bool { return e.Line == 4 }) {
		t.Errorf("the plan's errors are %v", p.Errors)
	}
}

func TestAGateNeedsAMappedDirectory(t *testing.T) {
	t.Parallel()

	w, repo := gateWorkspace(t)
	root := filepath.Dir(repo)
	for name, part := range map[string]string{
		"web":   "the workspace file " + w.Path + ` maps no repository "web"`,
		"gone":  w.Path + ` maps "gone" to ` + filepath.Join(root, "gone") + ", which is not there",
		"file":  filepath.Join(root, "note") + ", which is not a directory",
		"a b's": `maps no repository "a b's"`,
	} {
		_, err := w.GateDir(name, ".")
		r := refused(t, err, api.CodeUnmappedRepo, part)
		if want := "ratchet workspace map " + scope.Quote(name) + " <dir>"; !slices.Equal(r.Fix, []string{want}) || r.Path != w.Path {
			t.Errorf("%s: got %+v", name, r)
		}
		if _, err := w.Repository(name); err == nil {
			t.Errorf("%s: its file was read", name)
		}
	}

	var none *scope.Workspace
	_, err := none.GateDir("web", ".")
	r := refused(t, err, api.CodeUnmappedRepo, `"web"`, "no ratchet.json", "ratchet workspace init")
	if !slices.Equal(r.Fix, []string{"ratchet workspace init", "ratchet workspace map web <dir>"}) {
		t.Errorf("got %+v", r)
	}
}

func TestARepositoryFileIsReadWhenAskedFor(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-15/3")

	root := tree(t, map[string]string{
		"w/ratchet.json":       `{"version": 1, "workspace": {"repos": {"bad": "bad", "none": "none", "other": "other"}}}`,
		"w/bad/ratchet.json":   `{"version": 1, "repository": {"setup": "npm ci"}}`,
		"w/none/":              "",
		"w/other/ratchet.json": `{"version": 1}`,
	})
	// Finding the workspace does not read the repositories' files.
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Repository("bad")
	_ = refused(t, err, api.CodeBadSettings, filepath.Join(root, "w/bad/ratchet.json")+":1: ", `"repository.setup" has to be a list`)
	for _, name := range []string{"none", "other"} {
		repo, err := w.Repository(name)
		if err != nil || repo == nil || repo.Setup != nil || repo.Timeout != 0 || repo.Network {
			t.Errorf("%s: %+v, %v", name, repo, err)
		}
	}
}

// status.Gate cleans a gate's dir as text, as GATE-1 compares and records it, so
// ".." in a plan's gate is applied before any link is followed (DIS-6). The gate
// runs at the cleaned directory, inside the repository, where GateDir alone
// would refuse out/.. and would take deeplink/.. to sub.
func TestAPlansGateDirIsCleanedBeforeItIsResolved(t *testing.T) {
	t.Parallel()

	w, repo := gateWorkspace(t)
	for _, dir := range []string{"out/..", "deeplink/.."} {
		p := plan.Parse([]byte("---\nratchet: 1\nplan: p-00000001\nrepos: [api]\ngates: [{run: make, dir: " + dir +
			"}]\n---\n\n## Step\n\n- [ ] x\n"))
		commands, err := status.Gate(p, p.Steps()[0])
		if err != nil || len(commands) != 1 {
			t.Fatal(commands, err)
		}
		if got, err := w.GateDir(commands[0].Repo, commands[0].Dir); err != nil || got != repo {
			t.Errorf("%s: got %s, %v", dir, got, err)
		}
	}
}
