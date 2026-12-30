package scope

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
)

// Request is what the search for the workspace file takes from the caller.
type Request struct {
	// Dir is the working directory.
	Dir string
	// Workspace is the value of --workspace, when supplied.
	Workspace string
	// Plan is the value of --plan, when supplied.
	Plan string
	// Folder is the value of --dir, when supplied.
	Folder string
	// Env is the environment, which says where the user's file is.
	Env []string
}

// Workspace is a workspace file that was read.
type Workspace struct {
	// Path is the settings file path, with links in its parent folder resolved.
	Path string
	// Dir is the folder that holds the file or its symlink and anchors relative paths.
	Dir string
	// File is the parsed settings file.
	File *File
	// Mappings are the entries of "repos", in order.
	Mappings []Mapping

	// flags are the scope flags that a printed command repeats (AGC-7).
	flags    string
	userFile string
}

// MappingState says whether a mapped directory can be used for a repository's
// gates (DIS-6). An unusable mapping leaves the rest of the file in use.
type MappingState string

const (
	// MappingStateDirectory means the path resolves to a directory.
	MappingStateDirectory MappingState = "directory"
	// MappingStateMissing means the mapped path does not exist.
	MappingStateMissing MappingState = "missing"
	// MappingStateNotDirectory means the mapped path resolves to a non-directory.
	MappingStateNotDirectory MappingState = "not-directory"
	// MappingStateUnreadable means the mapped path cannot be inspected.
	MappingStateUnreadable MappingState = "unreadable"
)

// Mapping is where one repository is.
type Mapping struct {
	// Entry is the name and path declared in the settings file.
	Entry
	// Dir is the absolute path, with links resolved where the directory is
	// there.
	Dir string
	// State reports whether the directory can be used.
	State MappingState
}

// Find returns the workspace file (DIS-5), and nil when there is none.
func Find(q Request) (*Workspace, error) {
	w, broken, err := locate(q, true)
	switch {
	case err != nil:
		return nil, err
	case len(broken) > 0:
		refusal := badSettings(broken[0].path, broken[0].problems)
		refusal.Fix = []string{broken[0].command()}
		return nil, refusal
	}
	return w, nil
}

// brokenFile is a settings file and what is wrong with it.
type brokenFile struct {
	path     string
	problems []Problem
	// named is true for the file that --workspace names.
	named bool
}

// command returns the command that reports the file's problems. A file that
// --workspace names can have any name, and check takes only one name for a
// settings file.
func (b brokenFile) command() string {
	flag := ""
	if b.named {
		flag = "--workspace "
	}
	return "ratchet check " + flag + Quote(b.path)
}

// locate searches for the workspace file, and returns each file it read that has
// a problem. With strict it stops at the first of them. Without it, a file with
// a "workspace" object is taken as the workspace with its problems, so that the
// rest of what it says can still be checked.
func locate(q Request, strict bool) (*Workspace, []brokenFile, error) {
	if q.Workspace != "" {
		return named(q)
	}
	dir, err := workingDir(q.Dir)
	if err != nil {
		return nil, nil, err
	}
	root := WorkTreeRoot(dir)
	// The candidates run from the working directory to the parent of the work
	// tree's root. Outside a work tree only the working directory is one.
	candidates := []string{dir}
	if root != "" {
		last := filepath.Dir(root)
		for dir != last && dir != filepath.Dir(dir) {
			dir = filepath.Dir(dir)
			candidates = append(candidates, dir)
		}
	}
	// The outermost file wins, so they are read from the outside in, and one
	// with a problem is refused: an outer file whose "workspace" is misspelled
	// would otherwise give way to an inner one without a sign.
	var broken []brokenFile
	for i := len(candidates) - 1; i >= 0; i-- {
		w, problems, err := inspect(filepath.Join(candidates[i], FileName), q.Env)
		if err != nil {
			return nil, nil, err
		}
		if len(problems) > 0 {
			broken = append(broken, brokenFile{path: w.Path, problems: problems})
			if strict {
				return nil, broken, nil
			}
		}
		if w != nil && w.File.Workspace != nil {
			return w, broken, nil
		}
	}
	return nil, broken, nil
}

// workingDir resolves the links of the working directory.
func workingDir(dir string) (string, error) {
	// An empty one, as after the directory was removed, would make every
	// relative path one of the process's own.
	if !filepath.IsAbs(dir) {
		return "", &api.Refusal{Code: api.CodeIO, Message: "the working directory cannot be read; change to one that is there"}
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", unreadable(dir, err)
	}
	return resolved, nil
}

// named reads the file that --workspace names.
func named(q Request) (*Workspace, []brokenFile, error) {
	path := q.Workspace
	if !filepath.IsAbs(path) {
		dir, err := workingDir(q.Dir)
		if err != nil {
			return nil, nil, err
		}
		path = atFolder(dir, path)
	}
	noSuchPath := func(what string) error {
		return &api.Refusal{
			Code:    api.CodeNoSuchPath,
			Message: fmt.Sprintf("--workspace %s: %s; give the path of a workspace's %s", q.Workspace, what, FileName),
			Path:    path,
		}
	}
	switch info, err := os.Stat(path); {
	case absent(err):
		return nil, nil, noSuchPath("there is no file at " + path)
	case err != nil:
		return nil, nil, unreadable(path, err)
	case info.IsDir():
		return nil, nil, noSuchPath(path + " is a folder")
	}
	folder, base := filepath.Split(path)
	w, problems, err := inspect(filepath.Join(realPath(folder), base), q.Env)
	switch {
	case err != nil:
		return nil, nil, err
	case w == nil:
		return nil, nil, noSuchPath("there is no file at " + path)
	}
	if len(problems) == 0 && w.File.Workspace == nil {
		problems = []Problem{{Message: `the file has no "workspace" object, so --workspace cannot use it`}}
	}
	var broken []brokenFile
	if len(problems) > 0 {
		broken = []brokenFile{{path: w.Path, problems: problems, named: true}}
	}
	if w.File.Workspace == nil {
		return nil, broken, nil
	}
	w.flags = " --workspace " + Quote(q.Workspace)
	return w, broken, nil
}

// inspect reads the settings file at a path whose folder is resolved, with every
// problem of the file and of its mappings. The workspace is nil when nothing is
// at the path.
func inspect(path string, env []string) (*Workspace, []Problem, error) {
	w := &Workspace{Path: path, Dir: filepath.Dir(path), userFile: userFile(env)}
	file, problems, err := inspectFile(path, w.role(path))
	if err != nil || file == nil {
		return nil, nil, err
	}
	w.File = file
	mappingProblems, err := w.readMappings()
	if err != nil {
		return nil, nil, err
	}
	problems = append(problems, mappingProblems...)
	sortByLine(problems)
	return w, problems, nil
}

// readMappings resolves the file's mappings and reports any below a work tree.
func (w *Workspace) readMappings() ([]Problem, error) {
	if w.File.Workspace == nil {
		return nil, nil
	}
	var problems []Problem
	for _, entry := range w.File.Workspace.Repos {
		m, problem, err := w.mapping(entry)
		if err != nil {
			return nil, err
		}
		if problem != nil {
			problems = append(problems, *problem)
		}
		w.Mappings = append(w.Mappings, m)
	}
	return problems, nil
}

// pathProblems reports settings paths that cannot be used.
func (w *Workspace) pathProblems() []Problem {
	if w.File.Workspace == nil {
		return nil
	}
	var problems []Problem
	for _, m := range w.Mappings {
		if what := unusable(m.State); what != "" {
			problems = append(problems, Problem{Line: m.Line, Message: `"workspace.repos.` + m.Name + `" maps to ` + m.Dir + ", which " + what})
		}
	}
	for _, entry := range w.File.Workspace.Plans {
		_, what, err := resolveFolder(atFolder(w.Dir, entry.Path))
		if err != nil {
			what = err.Error()
		}
		if what != "" {
			problems = append(problems, Problem{Line: entry.Line, Message: `"workspace.plans" lists ` + entry.Path + ": " + what})
		}
	}
	return problems
}

// role tells the user's file from the others, by the file and not its name.
func (w *Workspace) role(path string) Role {
	if w.userFile == "" {
		return RoleShared
	}
	user, userErr := os.Stat(w.userFile)
	this, thisErr := os.Stat(path)
	if userErr == nil && thisErr == nil && os.SameFile(user, this) {
		return RoleUser
	}
	return RoleShared
}

// mapping resolves one entry of "repos". A problem is returned for a directory
// below the root of its work tree (DIS-6).
func (w *Workspace) mapping(entry Entry) (Mapping, *Problem, error) {
	written := atFolder(w.Dir, entry.Path)
	m := Mapping{Entry: entry, Dir: realPath(written), State: MappingStateDirectory}
	switch info, err := os.Stat(written); {
	case absent(err):
		m.State = MappingStateMissing
	case err != nil:
		m.State = MappingStateUnreadable
	case !info.IsDir():
		m.State = MappingStateNotDirectory
	}
	if m.State != MappingStateDirectory {
		return m, nil, nil
	}
	// A directory that cannot be searched can still be stat'ed. It refuses the
	// repository's gates, and not every command that reads the file.
	if _, err := os.Stat(written + string(filepath.Separator) + "."); err != nil {
		m.State = MappingStateUnreadable
		return m, nil, nil //nolint:nilerr // The state carries the failure.
	}
	root := WorkTreeRoot(m.Dir)
	if root == "" || root == m.Dir {
		return m, nil, nil
	}
	sub, err := filepath.Rel(root, m.Dir)
	if err != nil {
		return m, nil, errors.Wrapf(err, "finding %s below %s", m.Dir, root)
	}
	return m, &Problem{Line: entry.Line, Message: fmt.Sprintf(
		`"workspace.repos.%s" is a subfolder of the git work tree at %s; map %q to that root, and give its gates "dir": %q`,
		entry.Name,
		root,
		entry.Name,
		filepath.ToSlash(sub),
	)}, nil
}

// directory returns the mapping of a repository that has a directory to use.
// The workspace may be nil.
func (w *Workspace) directory(repo string) (Mapping, error) {
	refuse := func(format string, args ...any) error {
		r := &api.Refusal{Code: api.CodeUnmappedRepo, Message: fmt.Sprintf(format, args...)}
		flags := ""
		if w != nil {
			r.Path, flags = w.Path, w.flags
		}
		target := Quote(repo) + " <dir>"
		command := "ratchet workspace map " + target + flags
		// After --, a name that starts with - is not read as a flag, and no
		// flag can follow.
		if strings.HasPrefix(repo, "-") {
			command = "ratchet workspace map" + flags + " -- " + target
		}
		r.Fix = []string{command}
		if w == nil {
			r.Fix = []string{"ratchet workspace init", command}
		}
		return r
	}
	if w == nil {
		return Mapping{}, refuse("the repository %q is not mapped, because no %s with a \"workspace\" object was found; "+
			"run ratchet workspace init, then map the repository", repo, FileName)
	}
	for _, m := range w.Mappings {
		if m.Name != repo {
			continue
		}
		switch m.State {
		case MappingStateDirectory:
			return m, nil
		case MappingStateMissing:
			if missing := missingPart(m.Dir); missing != m.Dir {
				return Mapping{}, refuse("%s maps %q to %s, and %s is not there", w.Path, repo, m.Dir, missing)
			}
			return Mapping{}, refuse("%s maps %q to %s, which is not there", w.Path, repo, m.Dir)
		case MappingStateNotDirectory:
			return Mapping{}, refuse("%s maps %q to %s, which is not a directory", w.Path, repo, m.Dir)
		case MappingStateUnreadable:
			return Mapping{}, refuse("%s maps %q to %s, which cannot be read", w.Path, repo, m.Dir)
		}
	}
	return Mapping{}, refuse("the workspace file %s maps no repository %q", w.Path, repo)
}

// NotReusable says why the gates of a repository can never have their passes
// reused, and returns "" when they can or the repository has no directory
// (DIS-6).
func (w *Workspace) NotReusable(repo string) string {
	m, err := w.directory(repo)
	if err != nil || WorkTreeRoot(m.Dir) != "" {
		return ""
	}
	return fmt.Sprintf("%q maps to a folder outside any git work tree", repo)
}

// GateDir returns the directory that a gate runs in: dir below the directory
// that the workspace maps the repository to (DIS-6). It does not depend on how
// the plan was found. The directory may not be there yet. The workspace may be
// nil.
func (w *Workspace) GateDir(repo, dir string) (string, error) {
	m, err := w.directory(repo)
	if err != nil {
		return "", err
	}
	found, err := below(m.Dir, dir)
	if err != nil {
		return "", &api.Refusal{
			Code: api.CodeUnmappedRepo,
			Message: fmt.Sprintf(
				"a gate of %q cannot run in %q below %s: %s; give a folder inside the repository",
				repo,
				dir,
				m.Dir,
				err,
			),
			Path: w.Path,
		}
	}
	return found, nil
}

// Repository returns the "repository" object of the file at the root of the
// repository's directory, which is empty when there is no file or object
// (GATE-15). It is read when it is asked for, so that a view that needs no gate
// is not refused for it. The workspace may be nil.
func (w *Workspace) Repository(repo string) (*Repository, error) {
	m, err := w.directory(repo)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(m.Dir, FileName)
	file, problems, err := inspectFile(path, w.role(path))
	switch {
	case err != nil:
		return nil, err
	case len(problems) > 0:
		return nil, badSettings(path, problems)
	case file == nil || file.Repository == nil:
		return &Repository{}, nil
	}
	return file.Repository, nil
}
