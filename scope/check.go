package scope

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
)

// Finding is what is wrong with a settings file (AGC-22).
type Finding struct {
	// File is the absolute path of the settings file.
	File string
	// Line locates the finding and is 0 for a finding about the whole file.
	Line int
	// Code identifies the kind of finding.
	Code api.FindingCode
	// Message describes the problem in the settings file.
	Message string
}

// Logs is the "logs" folder that a settings file names.
type Logs struct {
	// File is the settings file that names the log directory.
	File string
	// Line is the line of the logs setting.
	Line int
	// Dir is the log directory path, with existing links resolved.
	Dir string
}

// Inspection is what the check of a scope or of named paths reads.
type Inspection struct {
	// Listing holds the plans. Those with Checked are to be reported on, and the
	// others are there for them to name.
	Listing *Listing
	// Findings are the problems found in the settings files that were checked.
	Findings []Finding
	// Logs lists the log directories found in the settings files that were checked.
	Logs []Logs
	// HasScope is false when nothing says which plans there are, so a check that
	// needs the others cannot be made.
	HasScope bool
	// Notices say what was not checked.
	Notices []string
	// Failures are what was asked for and could not be checked.
	Failures []error
	// Partial is true when some of the scope could not be read, so that a plan
	// cannot be said to be missing from it.
	Partial bool
}

// inspector reads for one check.
type inspector struct {
	search *search
	env    []string
	result *Inspection
	// workspace is the scope's, and nil with none.
	workspace *Workspace
	user      *Defaults
	// seen are the settings files that were checked.
	seen []os.FileInfo
	// noUser is the user's file when its defaults could not be read, and ""
	// otherwise.
	noUser string
	// broken are the files that the search for the workspace found problems in.
	broken []brokenFile
}

// Inspect reads what ratchet check looks at (AGC-22): with no path, every plan
// of the scope, the workspace file and the repository files it uses, and with
// paths, those files and every plan under those that are folders. A problem
// that would refuse another command is a finding here.
func Inspect(q Request, paths []string) (*Inspection, error) {
	dir, err := workingDir(q.Dir)
	if err != nil {
		return nil, err
	}
	// With paths given, a settings file that cannot be read is a failure, and
	// they are checked without it.
	var failed []error
	passOver := func(err error) error {
		var refusal *api.Refusal
		if len(paths) == 0 || !errors.As(err, &refusal) || refusal.Code != api.CodeIO {
			return err
		}
		failed = append(failed, err)
		return nil
	}
	workspace, broken, err := locate(q, false)
	if err != nil {
		if err = passOver(err); err != nil {
			return nil, err
		}
	}
	s := newSearch(q, dir, workspace)
	s.lenient = true
	in := &inspector{
		search: s, env: q.Env, workspace: workspace, broken: broken,
		result: &Inspection{Listing: s.listing, HasScope: s.hasScope()},
	}
	userProblems, err := in.readUser()
	if len(userProblems) > 0 || err != nil {
		in.noUser = userFile(q.Env)
	}
	if err != nil {
		if err = passOver(err); err != nil {
			return nil, err
		}
	}
	in.result.Failures = failed

	s.checking = len(paths) == 0
	s.beside = !s.checking
	if in.result.HasScope {
		if err := s.scope(q); err != nil {
			return nil, err
		}
	}
	// The plans read only for a dependency of --plan are not the scope's.
	for _, f := range s.listing.Plans {
		f.Checked = f.Checked && f.InScope
	}

	if len(paths) == 0 {
		err = in.scopeFiles(userProblems)
	} else {
		in.paths(paths)
		s.replaceWithGiven()
		in.unread()
		err = in.workspaceNotice()
	}
	if err != nil {
		return nil, err
	}
	in.result.Partial = s.partial
	s.listing.sort()
	return in.result, nil
}

// readUser reads the user's own file, whose defaults decide one finding.
func (in *inspector) readUser() ([]Problem, error) {
	path := userFile(in.env)
	if path == "" {
		return nil, nil
	}
	file, problems, err := inspectFile(path, RoleUser)
	if file != nil {
		in.user = file.Defaults
	}
	return problems, err
}

// scopeFiles checks the settings files that the scope uses.
func (in *inspector) scopeFiles(userProblems []Problem) error {
	l, broken := in.search.listing, in.broken
	if !in.result.HasScope {
		// With no workspace file and no flag there is nothing to check at all.
		if in.workspace == nil && len(broken) == 0 && len(userProblems) == 0 {
			return noScopeError(nil, l.flags)
		}
		// A broken file can be why there is no workspace, and writing another
		// would not help.
		why := ": " + noScopeError(in.workspace, l.flags).Error()
		if in.workspace == nil && len(broken) > 0 {
			why = ", because no workspace was read from " + broken[0].path + ", which has problems"
		}
		in.result.Notices = append(in.result.Notices, "no plan was checked"+why)
	}
	if len(userProblems) > 0 {
		path := userFile(in.env)
		in.problems(path, userProblems)
		if info, err := os.Stat(path); err == nil {
			in.seen = append(in.seen, info)
		}
	}
	// A file that the search passed over has only its problems to report.
	for _, b := range broken {
		switch {
		case in.workspace != nil && b.path == in.workspace.Path:
		// A file that --workspace names has a problem that the file alone does
		// not show: that it is no workspace's.
		case b.named:
			in.named(b)
		default:
			if err := in.settings(b.path); err != nil {
				return err
			}
		}
	}
	if in.workspace == nil {
		return nil
	}
	if err := in.settings(in.workspace.Path); err != nil {
		return err
	}
	for _, m := range in.workspace.Mappings {
		if m.State == MappingStateDirectory {
			if err := in.settings(filepath.Join(m.Dir, FileName)); err != nil {
				return err
			}
		}
	}
	return nil
}

// named reports the problems of the file that --workspace names and that gave
// no workspace.
func (in *inspector) named(b brokenFile) {
	if info, err := os.Stat(b.path); err == nil {
		if in.wasSeen(info) {
			return
		}
		in.seen = append(in.seen, info)
	}
	in.problems(b.path, b.problems)
}

// wasSeen reports a settings file that was checked.
func (in *inspector) wasSeen(info os.FileInfo) bool {
	return slices.ContainsFunc(in.seen, func(seen os.FileInfo) bool { return os.SameFile(seen, info) })
}

// paths checks what each path names. A path with nothing at it is not a finding,
// since a git hook passes the paths that a commit deletes, and neither is a file
// that is no plan or settings file, since it passes every staged one. Whatever
// else is not checked is a failure, and the other paths are still checked.
func (in *inspector) paths(paths []string) {
	s := in.search
	s.checking, s.given = true, true
	for _, written := range paths {
		if err := in.path(written); err != nil {
			in.result.Failures = append(in.result.Failures, err)
		}
	}
	s.given = false
	for _, f := range s.failures {
		in.result.Failures = append(in.result.Failures, f)
	}
	// Two paths, or a path and the search for the workspace, can lead to one
	// thing that cannot be read.
	said := map[string]struct{}{}
	in.result.Failures = slices.DeleteFunc(in.result.Failures, func(err error) bool {
		message := err.Error()
		_, repeated := said[message]
		said[message] = struct{}{}
		return repeated
	})
}

func (in *inspector) path(written string) error {
	s := in.search
	path := atFolder(s.listing.dir, written)
	folder, base := filepath.Split(path)
	// A name that is checked has to be that of a regular file.
	named := filepath.Base(path)
	notRegular := func() error {
		if !isMarkdown(named) && named != FileName {
			return nil
		}
		return s.cannotRead(strings.TrimRight(path, string(filepath.Separator)), errNotRegular, true)
	}
	info, err := os.Stat(path)
	switch {
	case absent(err):
		// A link to nothing is something, where its name is one that is checked.
		if _, linkErr := os.Lstat(path); linkErr == nil && (isMarkdown(base) || base == FileName) {
			return s.cannotRead(path, errors.New("it is a link to a file that is not there"), true)
		}
		in.result.Notices = append(in.result.Notices, written+": this path names no file or folder")
		return nil
	case err != nil:
		return s.cannotRead(path, err, true)
	case info.IsDir():
		// What the folder holds is checked all the same.
		if err := notRegular(); err != nil {
			return err
		}
		folder, _, err := resolveFolder(path)
		if err != nil {
			return s.cannotRead(path, err, true)
		}
		return s.walk(folder, "", false)
	}
	folder = realPath(folder)
	file := filepath.Join(folder, base)
	switch {
	// A pipe or a device is neither a plan nor settings.
	case !info.Mode().IsRegular():
		return notRegular()
	// The file of --workspace is a settings file whatever its name is.
	case base == FileName || in.isNamed(info):
		for _, b := range in.broken {
			if other, err := os.Stat(b.path); b.named && in.workspace == nil && err == nil && os.SameFile(info, other) {
				in.named(b)
				return nil
			}
		}
		return in.settings(file)
	case isMarkdown(base):
		s.root = filepath.Clean(folder)
		return s.read(file, base, false)
	}
	return nil
}

// isNamed reports the file that --workspace names.
func (in *inspector) isNamed(info os.FileInfo) bool {
	s := in.search
	if s.workspaceFlag == "" {
		return false
	}
	named := s.workspaceFlag
	if !filepath.IsAbs(named) {
		named = atFolder(s.listing.dir, named)
	}
	other, err := os.Stat(named)
	return err == nil && os.SameFile(info, other)
}

// unread warns of what could not be read and was not asked for. What was asked
// for too has already failed.
func (in *inspector) unread() {
	failed := map[string]struct{}{}
	for _, f := range in.search.failures {
		failed[f.Path] = struct{}{}
	}
	for _, f := range in.search.unread {
		if _, reported := failed[f.Path]; !reported {
			in.result.Notices = append(in.result.Notices, f.Message+
				"; it was not checked, and nothing in it is compared with what was")
		}
	}
}

// workspaceNotice says that a file of the workspace has problems, when the
// paths given did not include it.
func (in *inspector) workspaceNotice() error {
	var found brokenFile
	switch {
	case len(in.broken) > 0:
		found = in.broken[0]
	case in.workspace != nil:
		// The check of the file is made aside, for whether it finds anything: a
		// folder of plans that is not there is no problem to the search.
		aside := *in
		aside.result = &Inspection{}
		if err := aside.settings(in.workspace.Path); err != nil {
			return err
		}
		if len(aside.result.Findings) == 0 {
			return nil
		}
		found = brokenFile{path: in.workspace.Path, named: in.search.workspaceFlag != ""}
	default:
		return nil
	}
	if info, err := os.Stat(found.path); err == nil && in.wasSeen(info) {
		return nil
	}
	in.result.Notices = append(in.result.Notices, found.path+" has problems; run "+found.command())
	return nil
}

func (in *inspector) find(file string, line int, code api.FindingCode, message string) {
	in.result.Findings = append(in.result.Findings, Finding{File: file, Line: line, Code: code, Message: message})
}

func (in *inspector) problems(path string, problems []Problem) {
	for _, p := range problems {
		in.find(path, p.Line, api.FindingCodeBadSettings, p.Message)
	}
}

// settings checks one settings file, once however often it is asked for. A path
// with nothing at it is passed over.
func (in *inspector) settings(path string) error {
	if info, err := os.Stat(path); err == nil {
		if in.wasSeen(info) {
			return nil
		}
		in.seen = append(in.seen, info)
	}
	w, problems, err := inspect(path, in.env)
	if err != nil || w == nil {
		return err
	}
	in.problems(path, problems)
	object := w.File.Workspace
	// The workspace that says where the repositories are: the scope's, or the
	// file's own without one.
	mapping := in.workspace
	if mapping == nil && object != nil {
		mapping = w
	}
	if w.File.Repository != nil && mapping != nil && !mapping.maps(w.Dir) {
		in.find(path, 0, api.FindingCodeRepositoryMisplaced, `the "repository" object has no effect, because the file is `+
			"not at the root of a repository that "+mapping.Path+" maps")
	}
	if object == nil {
		return nil
	}
	in.problems(path, w.pathProblems())
	if object.Approval == ApprovalNone {
		switch {
		case in.user != nil && in.user.Approval == ApprovalEyeball:
			in.find(path, 0, api.FindingCodeApprovalLoosened, `"approval": "none" has no effect, because the user's `+
				`defaults say "eyeball", which a workspace file cannot turn off`)
		case in.noUser != "":
			in.result.Notices = append(in.result.Notices, "skipped the check for "+
				string(api.FindingCodeApprovalLoosened)+" of "+path+", because "+in.noUser+" cannot be read or has problems")
		}
	}
	if object.Logs.Path != "" {
		in.result.Logs = append(
			in.result.Logs,
			Logs{File: path, Line: object.Logs.Line, Dir: w.Logs()},
		)
	}
	return nil
}

// Logs returns the folder that "workspace.logs" names, with the links of what
// is there resolved, and "" when the workspace keeps no logs.
func (w *Workspace) Logs() string {
	if w == nil || w.File.Workspace == nil || w.File.Workspace.Logs.Path == "" {
		return ""
	}
	return realPath(atFolder(w.Dir, w.File.Workspace.Logs.Path))
}

// unusable says why a mapped directory cannot be used, and "" when it can.
func unusable(state MappingState) string {
	switch state {
	case MappingStateMissing:
		return "is not there"
	case MappingStateNotDirectory:
		return "is not a directory"
	case MappingStateUnreadable:
		return "cannot be read"
	case MappingStateDirectory:
	}
	return ""
}

// maps reports that the folder, a real path, is the root of a mapped repository.
func (w *Workspace) maps(folder string) bool {
	this, err := os.Stat(folder)
	if err != nil {
		return false
	}
	for _, m := range w.Mappings {
		if info, err := os.Stat(m.Dir); err == nil && os.SameFile(this, info) {
			return true
		}
	}
	return false
}
