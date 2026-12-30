package scope

import (
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// Kind says which of DIS-1's three ways gave the scope.
type Kind string

const (
	// KindPlan selects one plan by its path.
	KindPlan Kind = "plan"
	// KindFolder searches the directory supplied by the caller.
	KindFolder Kind = "folder"
	// KindWorkspace searches the directories listed in the workspace settings.
	KindWorkspace Kind = "workspace"
)

// Found is a plan that was read.
type Found struct {
	// File is the absolute path, with the links of its folders resolved.
	File string
	// Path is the file from the working directory, which output shows.
	Path string
	// Within is the path below the folder that was searched, with slashes, and
	// the file's name for one that --plan names. Where several paths lead to
	// the file, it is the first of them in order, and File goes with it.
	Within string
	// InScope is false for a plan that is read only because a plan that --plan
	// names can depend on it.
	InScope bool
	// Checked is true for a plan that Inspect is asked to report on.
	Checked bool
	// outside is true for a plan that was read only because its path was
	// given: the scope does not hold it, and neither does what --plan reads.
	outside bool
	// Root is the folder that was searched for it, and the file's own folder
	// for one that was named.
	Root string

	// paths are Within and the other paths below a searched folder that lead to
	// the file, each a name for it (DIS-3).
	paths   []string
	info    fs.FileInfo
	plan    *plan.Plan
	content []byte
}

// Listing is the plans of a command's scope.
type Listing struct {
	// Kind identifies how the scope was selected.
	Kind Kind
	// Workspace is nil when no workspace file was found.
	Workspace *Workspace
	// Plans are in the order of their paths within the scope.
	Plans []*Found
	// Warnings say what was not read and did not stop the command (ENG-6).
	Warnings []string

	// dir is the working directory, and flags the scope flags that a printed
	// command repeats (AGC-7).
	dir   string
	flags string
	// folders are those whose plans are the scope.
	folders []string
}

// Flags returns the scope flags of the command, which a printed command repeats
// (AGC-7). They begin with a space.
func (l *Listing) Flags() string { return l.flags }

// Open reads the plans of the scope (DIS-1): the file of --plan, else the
// folder of --dir, else the folders that the workspace file lists. The
// workspace file is found whichever gives the scope, since it says where the
// repositories are (DIS-5).
func Open(q Request) (*Listing, error) {
	dir, err := workingDir(q.Dir)
	if err != nil {
		return nil, err
	}
	workspace, err := Find(q)
	if err != nil {
		return nil, err
	}
	s := newSearch(q, dir, workspace)
	if !s.hasScope() {
		return nil, noScopeError(workspace, s.listing.flags)
	}
	if err := s.scope(q); err != nil {
		return nil, err
	}
	s.listing.sort()
	return s.listing, nil
}

// newSearch prepares the listing of a command, with no plan in it yet.
func newSearch(q Request, dir string, workspace *Workspace) *search {
	l := &Listing{Workspace: workspace, dir: dir}
	switch {
	case q.Plan != "":
		l.Kind, l.flags = KindPlan, " --plan "+Quote(q.Plan)
	case q.Folder != "":
		l.Kind, l.flags = KindFolder, " --dir "+Quote(q.Folder)
	default:
		l.Kind = KindWorkspace
	}
	if q.Workspace != "" {
		l.flags += " --workspace " + Quote(q.Workspace)
	}
	if workspace != nil {
		workspace.flags = l.flags
	}
	return &search{listing: l, workspaceFlag: q.Workspace, bySize: map[int64][]*Found{}}
}

// hasScope reports that a flag or the workspace file says which plans to read.
func (s *search) hasScope() bool {
	w := s.listing.Workspace
	return s.listing.Kind != KindWorkspace || w != nil && len(w.File.Workspace.Plans) > 0
}

// scope reads the plans of the scope, of which there has to be one.
func (s *search) scope(q Request) error {
	switch s.listing.Kind {
	case KindPlan:
		return s.planFile(q.Plan)
	case KindFolder:
		return s.folderFlag(q.Folder)
	case KindWorkspace:
	}
	return s.workspaceFolders(true)
}

// sort puts the plans in the order of their paths within the scope. Two files
// can have one path below two folders.
func (l *Listing) sort() {
	slices.SortFunc(l.Plans, func(a, b *Found) int {
		return cmp.Or(strings.Compare(a.Within, b.Within), strings.Compare(a.File, b.File))
	})
}

// noScopeError refuses a command with nothing to act on, and names every way to give
// it something (DIS-1).
func noScopeError(w *Workspace, flags string) error {
	const ways = "give --plan <file> or --dir <folder>, or list folders as \"plans\" in the \"workspace\" object of " +
		"a " + FileName
	r := &api.Refusal{
		Code:    api.CodeNoScope,
		Message: "there is no scope: " + ways + " (ratchet workspace init writes one)",
		Fix:     []string{"ratchet workspace init"},
	}
	if w != nil {
		r.Message = "there is no scope, because " + w.Path + " lists no folder of plans: " + ways +
			" (ratchet workspace plans <folder> adds one)"
		r.Path, r.Fix = w.Path, []string{"ratchet workspace plans <folder>" + flags}
	}
	return r
}

// search reads the plans of a scope, each file once however many paths lead to
// it.
type search struct {
	listing *Listing
	// workspaceFlag is the value of --workspace.
	workspaceFlag string
	// root is the folder being searched.
	root string
	// checking marks what is read as a plan to report on.
	checking bool
	// lenient passes over a folder of "plans" that is not there, which the
	// check of the workspace file reports.
	lenient bool
	// beside is set when paths are given: the plans of the scope are there for
	// those to name, so one that cannot be read is kept in unread and refuses
	// nothing. given is set while a path that was given is read, and what cannot
	// be read there is kept in failures. Neither stops the search.
	beside   bool
	given    bool
	unread   []*api.Refusal
	failures []*api.Refusal
	// partial is set when something that was not given could not be read and
	// refused nothing, so a plan cannot be said to be missing.
	partial bool
	// bySize holds the plans that were read, so that a new file is compared
	// only with those it could be.
	bySize map[int64][]*Found
}

// planFile reads the file that --plan names, and then what it can depend on:
// the workspace's folders, or without any the plan's own folder.
func (s *search) planFile(flag string) error {
	l := s.listing
	path := atFolder(l.dir, flag)
	noSuchPath := func(what string) error {
		return &api.Refusal{Code: api.CodeNoSuchPath, Message: "--plan " + flag + ": " + what, Path: path}
	}
	info, err := os.Stat(path)
	switch {
	case absent(err):
		return noSuchPath("there is no file at " + path + "; give the path of a plan file")
	case err != nil:
		return unreadable(path, err)
	case info.IsDir():
		return noSuchPath(path + " is a folder; name a folder with --dir")
	}
	// The folder's links are resolved and the file's name is kept, as for a
	// settings file that is a link.
	folder, base := filepath.Split(path)
	folder = realPath(folder)
	file := filepath.Join(folder, base)
	content, info, err := readPlan(file)
	if err != nil {
		return unreadable(file, err)
	}
	p := plan.Parse(content)
	if !p.IsPlan {
		// The command does not carry --plan, which would name the same file.
		flags := ""
		if s.workspaceFlag != "" {
			flags = " --workspace " + Quote(s.workspaceFlag)
		}
		return notAPlanError(flag, file, flags)
	}
	s.root = filepath.Clean(folder)
	named := s.add(file, base, info, p, content, true)

	// The other plans are read only to resolve depends_on. Without it, a plan
	// in a home folder would cause a search of all of it.
	switch w := l.Workspace; {
	case len(p.DependsOn) == 0:
	case w != nil && len(w.File.Workspace.Plans) > 0:
		err = s.workspaceFolders(false)
	default:
		err = s.walk(folder, "", false)
	}
	if err != nil {
		return err
	}
	// The plan that --plan names stands for any other of its ID, such as the
	// same plan in another checkout of the plan home.
	if id := p.ScopeID(); id != "" {
		s.remove(func(f *Found) bool { return f != named && f.plan.ScopeID() == id })
	}
	return nil
}

// remove takes plans out of the listing. A file that is read again is then
// listed again.
func (s *search) remove(unwanted func(*Found) bool) {
	s.listing.Plans = slices.DeleteFunc(s.listing.Plans, unwanted)
	for size, plans := range s.bySize {
		s.bySize[size] = slices.DeleteFunc(plans, unwanted)
	}
}

// replaceWithGiven puts each plan that was given from outside the scope in the
// place of the scope's plans with its ID, as --plan does, so that a second
// checkout of a plan home is checked as the first would be. Plans that were
// given are all kept, and where one of the scope's own was given, so are the
// others of the scope with its ID: each is then a duplicate (ID-2). What --plan
// reads for its dependencies counts as the scope's own.
func (s *search) replaceWithGiven() {
	replaced := map[string]struct{}{}
	for _, f := range s.listing.Plans {
		if f.outside && f.plan.ScopeID() != "" {
			replaced[f.plan.ScopeID()] = struct{}{}
		}
	}
	for _, f := range s.listing.Plans {
		if f.Checked && !f.outside {
			delete(replaced, f.plan.ScopeID())
		}
	}
	s.remove(func(f *Found) bool {
		_, replace := replaced[f.plan.ScopeID()]
		return !f.Checked && replace
	})
}

// readPlan returns the content of a regular file, and what the open file is.
func readPlan(file string) ([]byte, fs.FileInfo, error) {
	f, info, err := openRegular(file)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, errors.Wrap(err, "reading the file")
	}
	return content, info, nil
}

func (s *search) folderFlag(flag string) error {
	path := atFolder(s.listing.dir, flag)
	folder, what, err := resolveFolder(path)
	switch {
	case err != nil:
		return err
	case what != "":
		return &api.Refusal{Code: api.CodeNoSuchPath, Message: "--dir " + flag + ": " + what, Path: path}
	}
	s.listing.folders = append(s.listing.folders, folder)
	return s.walk(folder, "", true)
}

// workspaceFolders searches each folder of "plans". With inScope false the
// plans are only there to be depended on.
func (s *search) workspaceFolders(inScope bool) error {
	w := s.listing.Workspace
	for _, entry := range w.File.Workspace.Plans {
		path := atFolder(w.Dir, entry.Path)
		folder, what, err := resolveFolder(path)
		switch {
		case err != nil:
			// The folder cannot be reached, so whether it is there is unknown.
			if err := s.cannotRead(path, err, inScope); err != nil {
				return err
			}
			continue
		case what != "" && s.lenient:
			continue
		case what != "":
			return &api.Refusal{
				Code: api.CodeNoSuchPath,
				Message: w.Path + ":" + strconv.Itoa(entry.Line) + `: "workspace.plans" lists ` +
					strconv.Quote(entry.Path) + ": " + what + "; create the folder or correct the list",
				Path: w.Path,
				Line: entry.Line,
			}
		}
		if inScope {
			s.listing.folders = append(s.listing.folders, folder)
		}
		if err := s.walk(folder, "", inScope); err != nil {
			return err
		}
	}
	return nil
}

// resolveFolder follows the links of a folder that was named, and says what is
// wrong when it is not one (DIS-2).
func resolveFolder(path string) (folder, what string, err error) {
	folder, err = filepath.EvalSymlinks(path)
	if absent(err) {
		return "", "there is no folder at " + path, nil
	}
	if err != nil {
		return "", "", unreadable(path, err)
	}
	info, err := os.Stat(folder)
	switch {
	case err != nil:
		return "", "", unreadable(path, err)
	case !info.IsDir():
		return "", path + " is not a folder", nil
	}
	return folder, "", nil
}

// walk adds the plans at every depth below a folder, following no link.
func (s *search) walk(folder, within string, inScope bool) error {
	if within == "" {
		s.root = folder
	}
	entries, err := os.ReadDir(folder)
	switch {
	// A folder that was removed during the search holds nothing.
	case absent(err) && within != "":
		return nil
	case err != nil:
		return s.cannotRead(folder, err, inScope)
	}
	for _, entry := range entries {
		name := entry.Name()
		file := filepath.Join(folder, name)
		switch {
		case entry.IsDir():
			if !hidden(name) {
				if err := s.walk(file, within+name+"/", inScope); err != nil {
					return err
				}
			}
		// A link is not regular, and neither is a pipe.
		case entry.Type().IsRegular() && isMarkdown(name):
			if err := s.read(file, within+name, inScope); err != nil {
				return err
			}
		}
	}
	return nil
}

// read adds the file when it is a plan.
func (s *search) read(file, within string, inScope bool) error {
	content, info, err := readPlan(file)
	switch {
	// An editor's file can be gone by the time it is read.
	case absent(err):
		return nil
	case err != nil:
		return s.cannotRead(file, err, inScope)
	}
	for _, found := range s.bySize[info.Size()] {
		if os.SameFile(info, found.info) {
			// The plan that --plan names keeps its own name, and is not in the
			// scope again by a path that was found for its dependencies.
			if found.InScope == inScope {
				s.listing.alsoAt(found, file, within)
			}
			found.Checked = found.Checked || s.checking
			return nil
		}
	}
	if p := plan.Parse(content); p.IsPlan {
		s.add(file, within, info, p, content, inScope)
	}
	return nil
}

// cannotRead deals with a folder or a file of a search that cannot be read. It
// refuses a scope, since a listing without it would look like one with no such
// plan. Around the plan of --plan it is a warning, because an unresolved
// dependency refuses a start already. See search for what a check does.
func (s *search) cannotRead(path string, err error, inScope bool) error {
	var refusal *api.Refusal
	if !errors.As(err, &refusal) {
		refusal = unreadable(path, err)
	}
	switch {
	case s.given:
		s.failures = append(s.failures, refusal)
	case s.beside:
		s.partial = true
		s.unread = append(s.unread, refusal)
	case inScope:
		return refusal
	default:
		s.partial = true
		s.listing.Warnings = append(s.listing.Warnings, refusal.Message+"; no dependency is looked for in it")
	}
	return nil
}

func (s *search) add(file, within string, info fs.FileInfo, p *plan.Plan, content []byte, inScope bool) *Found {
	l := s.listing
	found := &Found{
		File: file, Path: l.fromDir(file), Within: within, InScope: inScope,
		Checked: s.checking, outside: s.given, Root: s.root, paths: []string{within}, info: info, plan: p, content: content,
	}
	s.bySize[info.Size()] = append(s.bySize[info.Size()], found)
	l.Plans = append(l.Plans, found)
	return found
}

// fromDir returns a file's path as output shows it.
func (l *Listing) fromDir(file string) string { return Shown(l.dir, file) }

// Shown returns a file's path from the folder dir, with slashes. A path that
// would climb out of it is left as it is, from the root, which is easier to
// read.
func Shown(dir, file string) string {
	if shown, err := filepath.Rel(dir, file); err == nil && shown != ".." &&
		!strings.HasPrefix(shown, ".."+string(filepath.Separator)) {
		file = shown
	}
	return filepath.ToSlash(file)
}

// alsoAt records another path to a plan that was read. Which of them was found
// first depends on the order of the folders, so the smallest is the one that
// shows.
func (l *Listing) alsoAt(f *Found, file, within string) {
	if cmp.Or(strings.Compare(within, f.Within), strings.Compare(file, f.File)) < 0 {
		f.Within, f.File, f.Path = within, file, l.fromDir(file)
	}
	if !slices.Contains(f.paths, within) {
		f.paths = append(f.paths, within)
		slices.Sort(f.paths)
	}
}

// isMarkdown reports a name that ends in .md, in any case.
func isMarkdown(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".md")
}

// Status returns the status of each of Plans, in their order. Dependencies are
// looked for among them all.
func (l *Listing) Status() []status.Entry {
	files := make([]status.File, len(l.Plans))
	for i, f := range l.Plans {
		files[i] = status.File{Path: f.Path, Content: f.content}
	}
	entries := status.Set(files)
	for i := range entries {
		l.answerNames(&entries[i])
	}
	return entries
}

// StatusWith is Status with other content for one of Plans, which has to be a
// plan's, such as the bytes that a write is about to replace. The listing keeps
// the content.
func (l *Listing) StatusWith(f *Found, content []byte) []status.Entry {
	f.content, f.plan = content, plan.Parse(content)
	return l.Status()
}

// answerNames adds to the error of a depends_on entry that is not a plan ID the
// ID of the plan it names, by the rule for plan names (ORD-8). A path from the
// working directory is left out, because the entry is written in a file.
func (l *Listing) answerNames(e *status.Entry) {
	for _, dependency := range e.Plan.DependsOn {
		if plan.IsID(dependency.ID) {
			continue
		}
		matches := matchScope(l.Plans, dependency.ID)
		if len(matches) != 1 || matches[0].plan.ID == "" {
			continue
		}
		named := matches[0].plan
		title := strconv.Quote(named.Title)
		if named.Title == "" {
			title = matches[0].Path
		}
		answer := fmt.Sprintf("; %q names %s, whose plan ID is %s", dependency.ID, title, named.ID)
		refusedSuffix := "not " + strconv.Quote(dependency.ID)
		for i := range e.Findings {
			if f := &e.Findings[i]; f.Line == dependency.Line && strings.HasSuffix(f.Message, refusedSuffix) {
				f.Message += answer
			}
		}
		for i := range e.Plan.Errors {
			if p := &e.Plan.Errors[i]; p.Line == dependency.Line && strings.HasSuffix(p.Message, refusedSuffix) {
				p.Message += answer
			}
		}
	}
}
