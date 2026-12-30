package scope_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/scope"
)

// tree makes the files and folders in a temporary folder, whose real path it
// returns, because a temporary folder is below a link on macOS. A name that
// ends in a slash is a folder.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if strings.HasSuffix(name, "/") {
			mkdir(t, path)
			continue
		}
		mkdir(t, filepath.Dir(path))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

const (
	emptyWorkspace = `{"version": 1, "workspace": {}}`
	repositoryOnly = `{"version": 1, "repository": {}}`
	appWorkspace   = `{"version": 1, "workspace": {"repos": {"app": "."}}}`
)

// find searches from dir below root, and returns the found file below root, or
// "" when there is none.
func find(t *testing.T, root, dir string) string {
	t.Helper()
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, dir)})
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		return ""
	}
	rel, err := filepath.Rel(root, w.Path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

// refused checks that an error is a refusal with the code, and that its message
// holds each part.
func refused(t *testing.T, err error, code api.Code, parts ...string) *api.Refusal {
	t.Helper()
	var r *api.Refusal
	if !errors.As(err, &r) {
		t.Fatalf("got %v, not a refusal", err)
	}
	if r.Code != code {
		t.Errorf("got the code %q, want %q: %s", r.Code, code, r.Message)
	}
	for _, part := range parts {
		if !strings.Contains(r.Message, part) {
			t.Errorf("the message %q does not hold %q", r.Message, part)
		}
	}
	return r
}

func TestARepositoryFileIsPassedOver(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-5/1")

	root := tree(t, map[string]string{
		"w/ratchet.json":     emptyWorkspace,
		"w/api/ratchet.json": repositoryOnly,
		"w/api/.git/HEAD":    "",
		// A file with neither object is passed over too.
		"w/api/internal/ratchet.json": `{"version": 1}`,
	})
	for _, dir := range []string{"w/api", "w/api/internal", "w"} {
		if got := find(t, root, dir); got != "w/ratchet.json" {
			t.Errorf("from %s: found %q", dir, got)
		}
	}
}

func TestTheOutermostWorkspaceFileWins(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-5/2")

	root := tree(t, map[string]string{
		"w/ratchet.json":     emptyWorkspace,
		"w/api/ratchet.json": emptyWorkspace,
		"w/api/.git/HEAD":    "",
	})
	if got := find(t, root, "w/api"); got != "w/ratchet.json" {
		t.Errorf("found %q", got)
	}
	// A relative value is read from the working directory.
	for _, file := range []string{filepath.Join(root, "w/api/ratchet.json"), "api/ratchet.json", "api/../api/ratchet.json"} {
		w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w"), Workspace: file})
		if err != nil {
			t.Fatal(err)
		}
		if w.Path != filepath.Join(root, "w/api/ratchet.json") || w.Dir != filepath.Join(root, "w/api") {
			t.Errorf("%s: read %s in %s", file, w.Path, w.Dir)
		}
	}
}

func TestTheSearchGoesOneFolderAboveTheWorkTree(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-5/3")

	root := tree(t, map[string]string{
		"w/ratchet.json":       emptyWorkspace,
		"w/api/.git/HEAD":      "",
		"w/web/.git/HEAD":      "",
		"w/api/internal/deep/": "",
	})
	for _, dir := range []string{"w/api/internal", "w/api/internal/deep", "w/web"} {
		if got := find(t, root, dir); got != "w/ratchet.json" {
			t.Errorf("from %s: found %q", dir, got)
		}
	}
}

func TestTheSearchStopsThere(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-5/4")

	root := tree(t, map[string]string{
		"home/ratchet.json":      emptyWorkspace,
		"home/src/api/.git/HEAD": "",
		"home/plain/":            "",
	})
	if got := find(t, root, "home/src/api"); got != "" {
		t.Errorf("a repository two levels below: found %q", got)
	}
	// Outside a work tree only the working directory is checked.
	if got := find(t, root, "home/plain"); got != "" {
		t.Errorf("outside a work tree: found %q", got)
	}
	if got := find(t, root, "home"); got != "home/ratchet.json" {
		t.Errorf("in the folder of the file: found %q", got)
	}
}

func TestALinkedWorkTreeFindsTheFileBesideIt(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-5/5")

	// The .git of a linked work tree is a file.
	root := tree(t, map[string]string{
		"w/ratchet.json":  emptyWorkspace,
		"w/api/.git/HEAD": "",
		"w/api-2/.git":    "gitdir: ../api/.git/worktrees/api-2\n",
		"w/api-2/cmd/":    "",
	})
	if got := find(t, root, "w/api-2/cmd"); got != "w/ratchet.json" {
		t.Errorf("found %q", got)
	}
}

func TestLinksOfTheWorkingDirectoryAreResolved(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json":          emptyWorkspace,
		"w/api/.git/HEAD":         "",
		"elsewhere/ratchet.json":  appWorkspace,
		"elsewhere/kept/app.json": appWorkspace,
	})
	link(t, filepath.Join(root, "w/api"), filepath.Join(root, "elsewhere/api"))
	if got := find(t, root, "elsewhere/api"); got != "w/ratchet.json" {
		t.Errorf("through a link: found %q", got)
	}

	// A file that is a link is read where it is found.
	mkdir(t, filepath.Join(root, "linked"))
	link(t, filepath.Join(root, "elsewhere/kept/app.json"), filepath.Join(root, "linked/ratchet.json"))
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "linked")})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "linked"); w.Dir != want || w.Mappings[0].Dir != want {
		t.Errorf("read in %s, mapped to %s", w.Dir, w.Mappings[0].Dir)
	}

	// --workspace resolves the links of the file's folder.
	link(t, filepath.Join(root, "linked"), filepath.Join(root, "alias"))
	w, err = scope.Find(scope.Request{Dir: root, Workspace: "alias/ratchet.json"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "linked/ratchet.json"); w.Path != want {
		t.Errorf("read %s", w.Path)
	}
}

func TestMappedDirectories(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/1")

	root := tree(t, map[string]string{
		"ws/w/ratchet.json": `{"version": 1, "workspace": {"repos": {"api": "../api", "gone": "../gone", "file": "../note"}}}`,
		"ws/api/":           "",
		"ws/note":           "",
		"deep/real/":        "",
		"deep/sibling/":     "",
		"ws/u/ratchet.json": `{"version": 1, "workspace": {"repos": {"s": "out/../sibling"}}}`,
	})
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "ws/w")})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range w.Mappings {
		rel, err := filepath.Rel(root, m.Dir)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Name+" "+filepath.ToSlash(rel)+" "+string(m.State))
	}
	want := []string{"api ws/api directory", "gone ws/gone missing", "file ws/note not-directory"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	// ".." after a link leaves the folder that the link leads to, as it does for
	// the system.
	link(t, filepath.Join(root, "deep/real"), filepath.Join(root, "ws/u/out"))
	w, err = scope.Find(scope.Request{Dir: filepath.Join(root, "ws/u")})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "deep/sibling"); w.Mappings[0].Dir != want {
		t.Errorf("mapped to %s, want %s", w.Mappings[0].Dir, want)
	}

	// ".." after a folder that is not there leads nowhere, so the part that is
	// missing is named.
	writeFile(
		t,
		filepath.Join(root, "ws/u/ratchet.json"),
		`{"version": 1, "workspace": {"repos": {"s": "nothing/../../api"}}}`,
	)
	w, err = scope.Find(scope.Request{Dir: filepath.Join(root, "ws/u")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.GateDir("s", ".")
	_ = refused(t, err, api.CodeUnmappedRepo, "nothing/../../api, and "+filepath.Join(root, "ws/u/nothing")+" is not there")

	// A missing directory is named below the folder that is there.
	writeFile(
		t,
		filepath.Join(root, "ws/u/ratchet.json"),
		`{"version": 1, "workspace": {"repos": {"s": "out/../gone/deeper"}}}`,
	)
	w, err = scope.Find(scope.Request{Dir: filepath.Join(root, "ws/u")})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "deep/gone/deeper"); w.Mappings[0].Dir != want {
		t.Errorf("mapped to %s, want %s", w.Mappings[0].Dir, want)
	}
}

func TestOneFileIsBothWorkspaceAndRepository(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/2")

	root := tree(t, map[string]string{
		"app/ratchet.json": string(fixture(t, "example.json")),
		"app/.git/HEAD":    "",
	})
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "app")})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := w.GateDir("app", ".")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := w.Repository("app")
	if err != nil {
		t.Fatal(err)
	}
	plans := w.File.Workspace.Plans
	if dir != filepath.Join(root, "app") || !slices.Equal(repo.Setup, []string{"npm ci"}) || plans[0].Path != "../specs/app" {
		t.Errorf("dir %s, repository %+v, plans %v", dir, repo, plans)
	}
}

func TestAMappingBelowAWorkTreeRootIsRefused(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json":            string(fixture(t, "subfolders.json")),
		"w/mono/.git/HEAD":          "",
		"w/mono/services/app/":      "",
		"w/mono/vendor/lib/.git":    "gitdir: ../../.git/modules/lib\n",
		"w/tree/.git":               "gitdir: ../mono/.git/worktrees/tree\n",
		"l/ratchet.json":            appWorkspace,
		"l/elsewhere/.git/HEAD":     "",
		"l/elsewhere/services/app/": "",
	})
	_, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w")})
	r := refused(
		t,
		err,
		api.CodeBadSettings,
		filepath.Join(root, "w/ratchet.json")+":3: ",
		`"workspace.repos.app" is a subfolder of the git work tree at `+filepath.Join(root, "w/mono"),
		`map "app" to that root, and give its gates "dir": "services/app"`,
	)
	// The submodule, the linked work tree and the missing directory are no
	// problem of the file.
	if r.Line != 3 || strings.Contains(r.Message, "more in this file") {
		t.Errorf("line %d: %s", r.Line, r.Message)
	}

	// The refusal shows the earliest line, of a mapping or of a key.
	writeFile(t, filepath.Join(root, "w/ratchet.json"), "{\"version\": 1, \"workspace\": {\n"+
		"\"repos\": {\"app\": \"mono/services/app\"},\n\"name\": 1}}")
	_, err = scope.Find(scope.Request{Dir: filepath.Join(root, "w")})
	_ = refused(t, err, api.CodeBadSettings, filepath.Join(root, "w/ratchet.json")+":2: ", "(and 1 more in this file)")

	// A link to a subfolder is one.
	link(t, filepath.Join(root, "l/elsewhere/services/app"), filepath.Join(root, "l/app"))
	_, err = scope.Find(scope.Request{Dir: filepath.Join(root, "l"), Workspace: "ratchet.json"})
	if err != nil {
		t.Errorf("the mapping of the folder itself: %v", err)
	}
	mkdir(t, filepath.Join(root, "s"))
	link(t, filepath.Join(root, "l/elsewhere/services/app"), filepath.Join(root, "s/app"))
	writeFile(t, filepath.Join(root, "s/ratchet.json"), `{"version": 1, "workspace": {"repos": {"app": "app"}}}`)
	_, err = scope.Find(scope.Request{Dir: filepath.Join(root, "s")})
	_ = refused(t, err, api.CodeBadSettings, filepath.Join(root, "l/elsewhere"), `"dir": "services/app"`)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAProblemInTheSearchRefuses(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		// The misspelled outer file does not give way to the inner one.
		"w/ratchet.json":     "{\"version\": 1,\n\"workspce\": {},\n\"x\": 1}",
		"w/api/ratchet.json": emptyWorkspace,
		"w/api/.git/HEAD":    "",
		// Files inside the one that is used are not read.
		"v/ratchet.json":     emptyWorkspace,
		"v/api/ratchet.json": "{",
		"v/api/.git/HEAD":    "",
		"i/api/ratchet.json": "{",
		"i/api/.git/HEAD":    "",
		"i/ratchet.json":     repositoryOnly,
	})
	_, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w/api")})
	path := filepath.Join(root, "w/ratchet.json")
	r := refused(t, err, api.CodeBadSettings, path+":2: ", `the nearest known key is "workspace"`, " (and 1 more in this file)")
	if r.Path != path || r.Line != 2 || !slices.Equal(r.Fix, []string{"ratchet check " + path}) {
		t.Errorf("got %+v", r)
	}
	if got := find(t, root, "v/api"); got != "v/ratchet.json" {
		t.Errorf("found %q", got)
	}
	_, err = scope.Find(scope.Request{Dir: filepath.Join(root, "i/api")})
	_ = refused(t, err, api.CodeBadSettings, filepath.Join(root, "i/api/ratchet.json"), "not valid JSON")
}

func TestWhatIsNotAReadableFileIsRefused(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"dir/ratchet.json/": "",
		"dangling/":         "",
		"loop/":             "",
		"pipe/":             "",
		"large/ratchet.json": `{"version": 1, "workspace": {"name": "` +
			strings.Repeat("a", 1024*1024) + `"}}`,
	})
	link(t, filepath.Join(root, "nowhere"), filepath.Join(root, "dangling/ratchet.json"))
	link(t, "ratchet.json", filepath.Join(root, "loop/ratchet.json"))
	if err := syscall.Mkfifo(filepath.Join(root, "pipe/ratchet.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]struct {
		code api.Code
		part string
	}{
		"dir": {
			code: api.CodeIO,
			part: "cannot be read: it is not a regular file",
		},
		"dangling": {
			code: api.CodeIO,
			part: "cannot be read: it is a link to a file that is not there",
		},
		"loop": {
			code: api.CodeIO,
			part: "cannot be read: too many levels of symbolic links",
		},
		"pipe": {
			code: api.CodeIO,
			part: "cannot be read: it is not a regular file",
		},
		"large": {
			code: api.CodeBadSettings,
			part: "the file is larger than 1 MiB",
		},
	} {
		_, err := scope.Find(scope.Request{Dir: filepath.Join(root, dir)})
		_ = refused(t, err, want.code, filepath.Join(root, dir, "ratchet.json")+": ", want.part)
	}

	for _, dir := range []string{"", "relative"} {
		_, err := scope.Find(scope.Request{Dir: dir})
		_ = refused(t, err, api.CodeIO, "the working directory cannot be read")
	}
	_, err := scope.Find(scope.Request{Dir: filepath.Join(root, "removed")})
	_ = refused(t, err, api.CodeIO, filepath.Join(root, "removed"))
}

// deny takes every permission away from a path until the test ends. It skips
// the test for root, which reads every file.
func deny(t *testing.T, path string, restore os.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, restore); err != nil {
			t.Error(err)
		}
	})
}

func TestAFileWithoutPermissionIsRefused(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json": emptyWorkspace,
		"m/ratchet.json": `{"version": 1, "workspace": {"repos": {"api": "closed/api"}}}`,
		"m/closed/api/":  "",
	})
	deny(t, filepath.Join(root, "w/ratchet.json"), 0o600)
	_, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w")})
	_ = refused(t, err, api.CodeIO, filepath.Join(root, "w/ratchet.json")+": cannot be read: permission denied")

	// A mapped directory that cannot be reached leaves the file in use.
	deny(t, filepath.Join(root, "m/closed"), 0o700)
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "m")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.GateDir("api", ".")
	_ = refused(t, err, api.CodeUnmappedRepo, "cannot be read")
}

// git passes over a .git folder that it cannot search, such as another user's
// in a shared folder like /tmp.
func TestAGitFolderWithoutPermissionIsPassedOver(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json":    emptyWorkspace,
		"w/api/.git/HEAD":   "",
		"w/api/sub/.git/":   "",
		"w/api/sub/deeper/": "",
	})
	deny(t, filepath.Join(root, "w/api/sub/.git"), 0o700)
	if got := find(t, root, "w/api/sub/deeper"); got != "w/ratchet.json" {
		t.Errorf("found %q", got)
	}
}

// git's older repositories have a link for HEAD, to a branch with no commit
// yet.
func TestAHeadThatIsALinkToNothingCounts(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"w/a/ratchet.json": emptyWorkspace, "w/a/api/.git/": "", "w/a/api/in/": ""})
	link(t, "refs/heads/main", filepath.Join(root, "w/a/api/.git/HEAD"))
	// The file beside the root is found only when its folder is a root.
	if got := find(t, root, "w/a/api/in"); got != "w/a/ratchet.json" {
		t.Errorf("found %q", got)
	}
}

func TestTheWorkspaceFlag(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"repository.json": repositoryOnly,
		"bad.json":        `{"version": 2}`,
		"ok.json":         emptyWorkspace,
		"folder/":         "",
	})
	for file, want := range map[string]struct {
		code api.Code
		part string
	}{
		"missing.json": {
			code: api.CodeNoSuchPath,
			part: "--workspace missing.json: there is no file at ",
		},
		"ok.json/below": {
			code: api.CodeNoSuchPath,
			part: "there is no file at ",
		},
		"folder": {
			code: api.CodeNoSuchPath,
			part: "folder is a folder; give the path of a workspace's ratchet.json",
		},
		"repository.json": {
			code: api.CodeBadSettings,
			part: `has no "workspace" object`,
		},
		"bad.json": {
			code: api.CodeBadSettings,
			part: `"version" is 2`,
		},
	} {
		_, err := scope.Find(scope.Request{Dir: root, Workspace: file})
		_ = refused(t, err, want.code, want.part)
	}

	// An absolute value needs no working directory.
	w, err := scope.Find(scope.Request{Workspace: filepath.Join(root, "ok.json")})
	if err != nil || w == nil {
		t.Fatal(w, err)
	}
	_, err = scope.Find(scope.Request{Workspace: "ok.json"})
	_ = refused(t, err, api.CodeIO, "the working directory cannot be read")
}

func TestAGitFolderWithNoHeadIsNoWorkTree(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"home/ratchet.json":      emptyWorkspace,
		"home/src/.git/":         "",
		"home/src/api/.git/HEAD": "",
		"w/ratchet.json":         `{"version": 1, "workspace": {"repos": {"app": "below/app"}}}`,
		"w/below/.git/":          "",
		"w/below/app/":           "",
	})
	// git passes over an empty .git folder, so neither the search nor a mapping
	// takes its folder for a root.
	if got := find(t, root, "home/src/api"); got != "" {
		t.Errorf("found %q", got)
	}
	if got := find(t, root, "w"); got != "w/ratchet.json" {
		t.Errorf("found %q", got)
	}
}

// A mapped directory that cannot be searched leaves the file in use, so that a
// view that runs no gate still works (DIS-6).
func TestAClosedMappedDirectoryLeavesTheFileInUse(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"repos": {"closed": "closed", "marker": "marker"}}}`,
		"w/closed/":      "",
		"w/marker/.git/": "",
	})
	deny(t, filepath.Join(root, "w/closed"), 0o700)
	deny(t, filepath.Join(root, "w/marker/.git"), 0o700)
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.GateDir("closed", ".")
	_ = refused(t, err, api.CodeUnmappedRepo, "which cannot be read")
	// git passes over a .git that it cannot search, so this is a folder to use.
	if dir, err := w.GateDir("marker", "."); err != nil || dir != filepath.Join(root, "w/marker") {
		t.Errorf("got %s, %v", dir, err)
	}
}

func TestThePrintedMapCommandNamesTheWorkspaceFile(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a b/ratchet.json":     emptyWorkspace,
		"a b/api/ratchet.json": emptyWorkspace,
		"a b/api/.git/HEAD":    "",
	})
	dir := filepath.Join(root, "a b/api")
	for file, flag := range map[string]string{"": "", "ratchet.json": " --workspace ratchet.json", "../ratchet.json": " --workspace ../ratchet.json"} {
		w, err := scope.Find(scope.Request{Dir: dir, Workspace: file})
		if err != nil {
			t.Fatal(err)
		}
		_, err = w.GateDir("web", ".")
		r := refused(t, err, api.CodeUnmappedRepo)
		if want := []string{"ratchet workspace map web <dir>" + flag}; !slices.Equal(r.Fix, want) {
			t.Errorf("--workspace %q: got %q, want %q", file, r.Fix, want)
		}
	}
}

func TestTheLargestSettingsFile(t *testing.T) {
	t.Parallel()

	const head, tail = `{"version": 1, "workspace": {"name": "`, `"}}`
	for size, ok := range map[int]bool{1024 * 1024: true, 1024*1024 + 1: false} {
		root := tree(t, map[string]string{"ratchet.json": head + strings.Repeat("a", size-len(head)-len(tail)) + tail})
		_, err := scope.Find(scope.Request{Dir: root})
		if (err == nil) != ok {
			t.Errorf("%d bytes: %.100v", size, err)
		}
	}
}

// A repository mapped to the user's own folder has the user's file at its root.
func TestTheUsersFileAtARepositorysRoot(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"config/ratchet/ratchet.json": `{"version": 1, "defaults": {}}`,
		"w/ratchet.json":              `{"version": 1, "workspace": {"repos": {"mine": "../config/ratchet"}}}`,
	})
	w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w"), Env: []string{"XDG_CONFIG_HOME=" + root + "/config"}})
	if err != nil {
		t.Fatal(err)
	}
	if repo, err := w.Repository("mine"); err != nil || repo.Setup != nil {
		t.Errorf("got %+v, %v", repo, err)
	}
}

func TestARepositoryNamedLikeAFlag(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"w/ratchet.json": emptyWorkspace})
	for file, want := range map[string]string{
		"":             "ratchet workspace map -- -x <dir>",
		"ratchet.json": "ratchet workspace map --workspace ratchet.json -- -x <dir>",
	} {
		w, err := scope.Find(scope.Request{Dir: filepath.Join(root, "w"), Workspace: file})
		if err != nil {
			t.Fatal(err)
		}
		_, err = w.GateDir("-x", ".")
		if r := refused(t, err, api.CodeUnmappedRepo); !slices.Equal(r.Fix, []string{want}) {
			t.Errorf("got %q", r.Fix)
		}
	}
}
