package scope

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/noonat/ratchet/internal/markdown"
	"github.com/noonat/ratchet/plan"
)

// FormatVersion is the newest version of a settings file that is read (DIS-4).
const FormatVersion = 1

// Problem is what is wrong at a line of a settings file.
type Problem struct {
	// Line is 0 for a problem with the whole file.
	Line int
	// Message describes the invalid setting.
	Message string
}

// Role says whose a settings file is, which decides the objects it may hold.
type Role string

const (
	// RoleShared is a workspace's or a repository's file.
	RoleShared Role = "shared"
	// RoleUser is the user's own file, which holds only defaults.
	RoleUser Role = "user"
)

// Commits says who commits the work (AGC-8).
type Commits string

const (
	// CommitsUser leaves the commit to the user.
	CommitsUser Commits = "user"
	// CommitsAgent lets the agent commit the work.
	CommitsAgent Commits = "agent"
)

// Approval says whether a run confirms a plan's approval (EYE-4).
type Approval string

const (
	// ApprovalEyeball enables approval confirmation in Eyeball.
	ApprovalEyeball Approval = "eyeball"
	// ApprovalNone leaves approval confirmation disabled in this file.
	ApprovalNone Approval = "none"
)

// File is the content of a ratchet.json file. A missing object is nil.
type File struct {
	// Version is the file format version.
	Version int
	// Workspace holds settings for the workspace.
	Workspace *WorkspaceObject
	// Repository holds settings specific to a repository.
	Repository *Repository
	// Defaults holds user settings that apply across workspaces.
	Defaults *Defaults
}

// WorkspaceObject is the "workspace" object. A value that the file leaves out
// is zero, or nil where zero is a value.
type WorkspaceObject struct {
	// Repos holds the repository paths as written, with their names.
	Repos []Entry
	// Plans holds the plan search directories as written.
	Plans []Entry
	// Logs is the configured path to the log directory.
	Logs Entry
	// LogDays is the number of days to retain logs.
	LogDays *int
	// Name is the workspace's configured name.
	Name string
	// Commits is this file's commit policy. CommitsFor resolves the effective policy.
	Commits Commits
	// Approval is this file's approval policy. ApprovalFor resolves the effective policy.
	Approval Approval
	// Run holds the configured run limits.
	Run RunLimits
}

// Entry is a path in a settings file, and for a repository its name.
type Entry struct {
	// Name is the repository's name, when the entry maps a repository.
	Name string
	// Path is the path as it appears in the file.
	Path string
	// Line is the line where the path is declared.
	Line int
}

// RunLimits is the "run" object (RUN-7, RUN-8, RUN-10).
type RunLimits struct {
	// Attempts limits the attempts for a step.
	Attempts *int
	// Operations limits the operations per attempt.
	Operations *int
	// Silence limits how long an attempt can go without progress.
	Silence time.Duration
	// RepeatWarn is the repetition count that triggers a warning.
	RepeatWarn *int
	// RepeatStop is the repetition count that stops the attempt.
	RepeatStop *int
	// TransportRetries limits retries after a transport failure.
	TransportRetries *int
	// Context is the requested context window in tokens.
	Context *int
}

// Repository is the "repository" object (GATE-15, RUN-11).
type Repository struct {
	// Setup lists the commands that prepare a fresh worktree.
	Setup []string
	// Timeout is the repository's default gate command timeout.
	Timeout time.Duration
	// Image is the container image for a local run.
	Image string
	// Network enables network access during local attempts.
	Network bool
}

// Defaults is the "defaults" object of the user's file.
type Defaults struct {
	// Commits supplies the commit policy when the workspace omits it.
	Commits Commits
	// Approval is the user's setting for confirming approval.
	Approval Approval
}

// The largest numbers that are read. A larger number of days would overflow a
// time.Duration, and a larger limit is a mistake.
const (
	maxLogDays = 100_000
	maxLimit   = 1_000_000_000
)

// field is a key that an object allows, with what reads its value into a T.
// Every object is read through a table of them, so that no allowed key goes
// unchecked.
type field[T any] struct {
	name string
	read func(r *reader, into *T, v value)
}

func keys[T any](fields []field[T]) []string {
	var names []string
	for _, f := range fields {
		names = append(names, f.name)
	}
	return names
}

// value is a node with the name that a message gives it, such as
// "repository.timeout" in quotes.
type value struct {
	*node
	name string
}

var workspaceFields = []field[WorkspaceObject]{
	{
		name: "repos",
		read: readRepos,
	},
	{
		name: "plans",
		read: func(r *reader, w *WorkspaceObject, v value) {
			r.list(v, func(item value) {
				if s, ok := r.text(item); ok {
					w.Plans = append(w.Plans, Entry{Path: s, Line: item.line})
				}
			})
		},
	},
	{
		name: "logs",
		read: func(r *reader, w *WorkspaceObject, v value) {
			if s, ok := r.text(v); ok {
				w.Logs = Entry{Path: s, Line: v.line}
			}
		},
	},
	{
		name: "log_days",
		read: func(r *reader, w *WorkspaceObject, v value) { w.LogDays = r.number(v, 0, maxLogDays) },
	},
	{
		name: "name",
		read: func(r *reader, w *WorkspaceObject, v value) { w.Name, _ = r.text(v) },
	},
	{
		name: "commits",
		read: func(r *reader, w *WorkspaceObject, v value) {
			w.Commits = choice(r, v, CommitsUser, CommitsAgent)
		},
	},
	{
		name: "run",
		read: func(r *reader, w *WorkspaceObject, v value) { readObject(r, v, &w.Run, runFields) },
	},
	{
		name: "approval",
		read: func(r *reader, w *WorkspaceObject, v value) {
			w.Approval = choice(r, v, ApprovalEyeball, ApprovalNone)
		},
	},
}

var runFields = []field[RunLimits]{
	{
		name: "attempts",
		read: func(r *reader, l *RunLimits, v value) { l.Attempts = r.number(v, 1, maxLimit) },
	},
	{
		name: "operations",
		read: func(r *reader, l *RunLimits, v value) { l.Operations = r.number(v, 1, maxLimit) },
	},
	{
		name: "silence",
		read: func(r *reader, l *RunLimits, v value) { l.Silence = r.duration(v) },
	},
	{
		name: "repeat_warn",
		read: func(r *reader, l *RunLimits, v value) { l.RepeatWarn = r.number(v, 1, maxLimit) },
	},
	{
		name: "repeat_stop",
		read: func(r *reader, l *RunLimits, v value) { l.RepeatStop = r.number(v, 1, maxLimit) },
	},
	{
		name: "transport_retries",
		read: func(r *reader, l *RunLimits, v value) { l.TransportRetries = r.number(v, 0, maxLimit) },
	},
	{
		name: "context",
		read: func(r *reader, l *RunLimits, v value) { l.Context = r.number(v, 1, maxLimit) },
	},
}

var repositoryFields = []field[Repository]{
	{
		name: "setup",
		read: func(r *reader, repo *Repository, v value) {
			r.list(v, func(item value) {
				if s, ok := r.text(item); ok {
					repo.Setup = append(repo.Setup, s)
				}
			})
		},
	},
	{
		name: "timeout",
		read: func(r *reader, repo *Repository, v value) { repo.Timeout = r.duration(v) },
	},
	{
		name: "image",
		read: func(r *reader, repo *Repository, v value) { repo.Image, _ = r.text(v) },
	},
	{
		name: "network",
		read: func(r *reader, repo *Repository, v value) {
			if r.expect(v, jsonKindBool) {
				repo.Network = v.boolean
			}
		},
	},
}

var defaultsFields = []field[Defaults]{
	{
		name: "commits",
		read: func(r *reader, d *Defaults, v value) { d.Commits = choice(r, v, CommitsUser, CommitsAgent) },
	},
	{
		name: "approval",
		read: func(r *reader, d *Defaults, v value) {
			d.Approval = choice(r, v, ApprovalEyeball, ApprovalNone)
		},
	},
}

var fileFields = []field[File]{
	// The version is read before the other keys.
	{
		name: "version",
		read: func(*reader, *File, value) {},
	},
	{
		name: "workspace",
		read: func(r *reader, f *File, v value) {
			if r.role == RoleUser {
				r.problem(v.line, `the user's file holds only "version" and "defaults"; move "workspace" to a workspace's ratchet.json`)
				return
			}
			f.Workspace = &WorkspaceObject{}
			readObject(r, v, f.Workspace, workspaceFields)
		},
	},
	{
		name: "repository",
		read: func(r *reader, f *File, v value) {
			if r.role == RoleUser {
				r.problem(v.line, `the user's file holds only "version" and "defaults"; move "repository" to the ratchet.json at a repository's root`)
				return
			}
			f.Repository = &Repository{}
			readObject(r, v, f.Repository, repositoryFields)
		},
	},
	{
		name: "defaults",
		read: func(r *reader, f *File, v value) {
			if r.role != RoleUser {
				r.problem(v.line, `"defaults" is allowed only in the user's file; set the value in "workspace", or move "defaults" to that file`)
				return
			}
			f.Defaults = &Defaults{}
			readObject(r, v, f.Defaults, defaultsFields)
		},
	},
}

// parse reads the content of a settings file. With a problem, the file is
// refused, and what is returned holds only what could be read.
func parse(content []byte, role Role) (*File, []Problem, error) {
	root, problems, err := parseJSON(content)
	switch {
	case err != nil:
		return nil, nil, err
	case root == nil:
		return &File{}, problems, nil
	}
	r := &reader{role: role, objects: objectsOf(role)}
	file := &File{}
	if root.kind != jsonKindObject {
		r.problem(root.line, "the file has to hold an object, not %s", root.kind)
		return file, r.problems, nil
	}
	// A newer format can have keys and values that this one does not allow, so
	// its version is all that is reported.
	version, newer := r.version(root)
	file.Version = version
	if !newer {
		r.problems = append(r.problems, problems...)
		readObject(r, value{node: root}, file, fileFields)
	}
	sortByLine(r.problems)
	return file, r.problems, nil
}

// sortByLine puts problems in the order of the file, since the first is the one
// that a refusal shows.
func sortByLine(problems []Problem) {
	slices.SortStableFunc(problems, func(a, b Problem) int { return a.Line - b.Line })
}

type reader struct {
	role Role
	// objects is set before the file is read. suggest cannot list the tables
	// itself, because they refer to it.
	objects  []objectKeys
	problems []Problem
}

func (r *reader) problem(line int, format string, args ...any) {
	r.problems = append(r.problems, Problem{Line: line, Message: fmt.Sprintf(format, args...)})
}

// version returns the file's version, or reports whether the file is of a newer
// format.
func (r *reader) version(root *node) (version int, newer bool) {
	i := slices.IndexFunc(root.members, func(m member) bool { return m.key == "version" })
	if i < 0 {
		r.problem(root.line, `the file has no "version" key; add "version": %d`, FormatVersion)
		return 0, false
	}
	v := root.members[i].value
	// The text is compared, so that a number too large for an int is still
	// reported as a newer version.
	whole := v.kind == jsonKindNumber && v.text != "" && strings.Trim(v.text, "0123456789") == "" && v.text[0] != '0'
	switch {
	case whole && v.text == strconv.Itoa(FormatVersion):
		return FormatVersion, false
	case whole:
		r.problem(
			v.line,
			`"version" is %s, and the newest that this Ratchet supports is %d; install a newer Ratchet`,
			v.text,
			FormatVersion,
		)
		return 0, true
	}
	r.problem(v.line, `"version" has to be the number %d, not %s`, FormatVersion, v.shown())
	return 0, false
}

// shown is how a message writes a value that is refused.
func (n *node) shown() string {
	switch n.kind {
	case jsonKindString:
		return strconv.Quote(n.text)
	case jsonKindNumber:
		return n.text
	case jsonKindBool:
		return strconv.FormatBool(n.boolean)
	}
	return string(n.kind)
}

// readObject reads an object by its table, in the order of the file.
func readObject[T any](r *reader, v value, into *T, fields []field[T]) {
	object := "the file"
	if v.name != "" {
		object = strconv.Quote(v.name)
	}
	if v.kind != jsonKindObject {
		r.problem(v.line, "%s has to be an object, not %s", object, v.shown())
		return
	}
	seen := map[string]int{}
	for _, m := range v.members {
		if first, ok := seen[m.key]; ok {
			r.problem(m.line, "%s has the key %q twice, first at line %d; remove one", object, m.key, first)
			continue
		}
		seen[m.key] = m.line
		name := m.key
		if v.name != "" {
			name = v.name + "." + m.key
		}
		i := slices.IndexFunc(fields, func(f field[T]) bool { return f.name == m.key })
		switch {
		case i < 0:
			r.problem(m.line, "%s has an unknown key %q; %s", object, m.key, r.suggest(v.name, m.key, keys(fields)))
		// version() has reported a null "version".
		case m.value.kind == jsonKindNull && name != "version":
			r.problem(m.value.line, "%q has no value; give it one or remove the key", name)
		default:
			fields[i].read(r, into, value{node: m.value, name: name})
		}
	}
}

// objectKeys is the keys of one object, with its name, "" for the file's own.
type objectKeys struct {
	name string
	keys []string
}

// objectsOf returns the keys of the objects that a file of the role can hold.
func objectsOf(role Role) []objectKeys {
	if role == RoleUser {
		return []objectKeys{{name: "", keys: keys(fileFields)}, {name: "defaults", keys: keys(defaultsFields)}}
	}
	return []objectKeys{
		{name: "", keys: keys(fileFields)},
		{name: "workspace", keys: keys(workspaceFields)},
		{name: "workspace.run", keys: keys(runFields)},
		{name: "repository", keys: keys(repositoryFields)},
	}
}

// suggest says what an unknown key was meant to be: the key of another object,
// or else the nearest key of its own.
func (r *reader) suggest(object, key string, known []string) string {
	// The top level of this file would refuse these too.
	switch {
	case key == "defaults" && r.role == RoleShared:
		return "it belongs in the user's " + FileName
	case key == "workspace" && r.role == RoleUser:
		return "it belongs in a workspace's " + FileName
	case key == "repository" && r.role == RoleUser:
		return "it belongs in the " + FileName + " at a repository's root"
	}
	for _, o := range r.objects {
		if o.name != object && slices.Contains(o.keys, key) {
			if o.name == "" {
				return "it belongs at the top level of the file"
			}
			return fmt.Sprintf("it belongs in %q", o.name)
		}
	}
	// Every key is at most as many edits away as both are long.
	most := len(key)
	for _, k := range known {
		most = max(most, len(k))
	}
	near, _ := markdown.NearMissWithin(key, known, most)
	return fmt.Sprintf("the nearest known key is %q", near)
}

func (r *reader) expect(v value, kind jsonKind) bool {
	if v.kind == kind {
		return true
	}
	r.problem(v.line, "%q has to be %s, not %s", v.name, kind, v.shown())
	return false
}

// text reads a string that is not blank. A blank one cannot mean anything, and
// is not read as a key that was left out.
func (r *reader) text(v value) (string, bool) {
	if !r.expect(v, jsonKindString) {
		return "", false
	}
	if strings.TrimSpace(v.text) == "" {
		r.problem(v.line, "%q is empty", v.name)
		return "", false
	}
	return v.text, true
}

// list passes each item of a list on.
func (r *reader) list(v value, read func(item value)) {
	if !r.expect(v, jsonKindList) {
		return
	}
	for i, item := range v.items {
		read(value{node: item, name: fmt.Sprintf("%s[%d]", v.name, i)})
	}
}

// number reads a whole number written in digits, from least to most.
func (r *reader) number(v value, least, most int) *int {
	// Atoi reads -0 as 0.
	if v.kind == jsonKindNumber && !strings.HasPrefix(v.text, "-") {
		if n, err := strconv.Atoi(v.text); err == nil && n >= least && n <= most {
			return &n
		}
	}
	r.problem(v.line, "%q has to be a whole number from %d to %d, not %s", v.name, least, most, v.shown())
	return nil
}

func (r *reader) duration(v value) time.Duration {
	if v.kind == jsonKindString {
		if d, ok := plan.ParseDuration(v.text); ok {
			return d
		}
	}
	r.problem(v.line, "%q has to be a time above zero with its unit, such as \"90s\" or \"10m\", not %s", v.name, v.shown())
	return 0
}

// choice reads one of the values that a key allows.
func choice[T ~string](r *reader, v value, allowed ...T) T {
	if v.kind == jsonKindString && slices.Contains(allowed, T(v.text)) {
		return T(v.text)
	}
	quoted := make([]string, len(allowed))
	for i, a := range allowed {
		quoted[i] = strconv.Quote(string(a))
	}
	r.problem(v.line, "%q has to be %s, not %s", v.name, strings.Join(quoted, " or "), v.shown())
	return ""
}

func readRepos(r *reader, w *WorkspaceObject, v value) {
	if !r.expect(v, jsonKindObject) {
		return
	}
	seen := map[string]int{}
	for _, m := range v.members {
		if first, ok := seen[m.key]; ok {
			r.problem(m.line, "%q maps %q twice, first at line %d; remove one", v.name, m.key, first)
			continue
		}
		seen[m.key] = m.line
		if strings.TrimSpace(m.key) == "" {
			r.problem(m.line, "%q has a repository with no name", v.name)
			continue
		}
		if dir, ok := r.text(value{node: m.value, name: v.name + "." + m.key}); ok {
			w.Repos = append(w.Repos, Entry{Name: m.key, Path: dir, Line: m.line})
		}
	}
}
