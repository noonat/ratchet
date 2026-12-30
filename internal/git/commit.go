package git

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
)

// CommitOptions are those of a commit.
type CommitOptions struct {
	// Paths are the files to commit, added, changed or deleted. A folder stands
	// for the files under it. A path where a file took the place of a folder, or
	// a folder that of a file, removes the old one though it is not named, as a
	// tree cannot hold both.
	Paths []string
	// Message is the whole message.
	Message string
	// Timeout is the repository's gate timeout. Zero is the default.
	Timeout time.Duration
}

// CommitResult is a commit that was made.
type CommitResult struct {
	// Commit is the object ID of the commit that was made.
	Commit string
	// Warnings say what went wrong after the commit was made, or beside it. The
	// caller prints them (ENG-6).
	Warnings []string
}

// ErrOutcomeUnknown is returned when Ratchet cannot tell whether the commit was
// made. The caller looks before it commits again.
var ErrOutcomeUnknown = errors.New("whether the commit was made is not known")

// Commit commits the named paths with the hooks and signing that the user
// configured. A commit that was made is returned as made, or as
// ErrOutcomeUnknown where Ratchet cannot tell, and never as one that was not.
func (g *CLI) Commit(ctx context.Context, root string, o CommitOptions) (CommitResult, error) {
	if len(o.Paths) == 0 || o.Message == "" {
		return CommitResult{}, errors.New("a commit needs paths and a message")
	}
	for _, p := range o.Paths {
		if err := CheckPath(p); err != nil {
			return CommitResult{}, err
		}
	}
	timeout := o.Timeout
	if timeout == 0 {
		timeout = gateTimeout
	}
	before, err := g.Head(ctx, root)
	if err != nil {
		return CommitResult{}, err
	}
	// Git commits a new file by name only when the index has an entry for it. An
	// add that fails on one path has made entries for the others.
	intent, err := g.addIntent(ctx, root, o.Paths)
	if err != nil {
		after := context.WithoutCancel(ctx)
		return CommitResult{}, g.unstage(after, root, intent, g.withLockNote(after, root, err))
	}

	// Read fails only when the system has no random source, and then it panics.
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	// Git puts this in front of the reflog's entry for the commit, which shows
	// that it is this one though a hook rewrote its message.
	action := "commit (ratchet " + hex.EncodeToString(id) + ")"

	out, runErr := g.run(ctx, command{
		dir: root, commit: true, writes: true, timeout: timeout,
		set: []string{"GIT_REFLOG_ACTION=" + action},
		// By the name alone, git would take a folder that stands where HEAD has a
		// file for a submodule.
		stdin: zeroed(intent.specs(o.Paths)),
		args: []string{
			"commit",
			"--quiet",
			"--only",
			"--cleanup=whitespace",
			"--message=" + o.Message,
			"--pathspec-from-file=-",
			"--pathspec-file-nul",
		},
	})

	// The context can be the reason git stopped, after the commit.
	after := context.WithoutCancel(ctx)
	exited := out.result.End == proc.EndExited && out.result.Code == 0
	made, err := g.outcome(after, root, action, before.Commit, intent.specs(o.Paths), exited)
	if err != nil {
		return CommitResult{}, errors.WithMessage(errors.Wrap(ErrOutcomeUnknown, err.Error()), "committing in "+root)
	}
	if made == "" {
		if runErr == nil {
			runErr = errors.New("git commit made no commit in " + root)
		}
		runErr = g.withLockNote(after, root, runErr)
		return CommitResult{}, g.unstage(after, root, intent, runErr)
	}

	result := CommitResult{Commit: made}
	if runErr != nil {
		warning := "the commit " + made + " was made, and then: " + runErr.Error()
		if len(out.result.Holders) > 0 {
			warning += "; still running: " + strings.Join(out.result.Holders, ", ")
		} else if errors.Is(runErr, proc.ErrOutputHeld) {
			warning += "; Ratchet cannot name the process"
		}
		result.Warnings = append(result.Warnings, warning)
		if note := g.lockNote(after, root); note != "" {
			result.Warnings = append(result.Warnings, note)
		}
	}
	if len(intent.skipped) > 0 {
		result.Warnings = append(
			result.Warnings,
			"git left out of the commit what is marked skip-worktree: "+quoted(intent.skipped),
		)
	}
	return result, nil
}

// outcome returns the commit that a git commit on top of before made, "" when it
// made none, and an error when that cannot be told. exited says that git exited
// 0.
//
// Only a commit in HEAD's history counts, and it is the one of HEAD's first
// parents that has before as its own. A hook that amends the commit leaves the
// amended one there, and one that commits and undoes it leaves nothing. Without
// an exit of 0 the reflog has to show the commit under the call's action. A hook
// inherits the action and can commit on before itself, and git then fails to
// move HEAD, so the commit also has to hold the named paths as they are on disk.
func (g *CLI) outcome(ctx context.Context, root, action, before string, specs []string, exited bool) (string, error) {
	head, err := g.Head(ctx, root)
	if err != nil {
		return "", err
	}
	if head.Commit == before {
		if exited {
			return "", errors.New("git commit exited 0, and HEAD is where it was")
		}
		return "", nil
	}
	made, err := g.childOf(ctx, root, before, before+".."+head.Commit)
	switch {
	case err != nil:
		return "", err
	case made == "":
		return "", errors.New("HEAD moved, and its history has no commit on top of " + before)
	case exited:
		return made, nil
	}
	out, err := g.run(ctx, command{dir: root, args: []string{
		"log",
		"--walk-reflogs",
		"--no-show-signature",
		"--fixed-strings",
		"--grep-reflog=" + action,
		"-z",
		"--format=%H",
		"HEAD",
		"--",
	}})
	if err != nil {
		return "", err
	}
	if !slices.Contains(records(out.stdout), made) {
		return "", errors.New("HEAD moved, and the reflog does not show that this commit moved it")
	}
	_, err = g.run(ctx, command{dir: root, args: append([]string{
		"diff", "--quiet", "--no-ext-diff", "--no-renames", "--ignore-submodules=dirty", made, "--",
	}, specs...)})
	if err != nil {
		return "", errors.WithMessage(err, "the commit "+made+" may be one that a hook made")
	}
	return made, nil
}

// childOf returns the commit among the first parents of the range whose first
// parent is parent, or "".
func (g *CLI) childOf(ctx context.Context, root, parent, commits string) (string, error) {
	out, err := g.run(ctx, command{dir: root, args: []string{
		"log", "--first-parent", "--no-show-signature", "-z", "--format=%H %P", commits, "--",
	}})
	if err != nil {
		return "", err
	}
	for _, line := range records(out.stdout) {
		if ids := strings.Fields(line); len(ids) > 1 && ids[1] == parent {
			return ids[0], nil
		}
	}
	return "", nil
}

// intent is what addIntent changed in the index, and what it saw there.
type intent struct {
	// added are the paths that got an entry, and dropped the entries that one of
	// those replaced, as a file does that stood where a folder now is.
	added   []string
	dropped []entry
	// folders are the named paths that are folders on disk, other than the folder
	// of a submodule.
	folders map[string]struct{}
	// skipped are the files at or under the named paths that git leaves out of a
	// commit, because the index marks them skip-worktree.
	skipped []string
}

// specs returns the pathspecs of the commit of the named paths.
func (i intent) specs(paths []string) []string {
	specs := make([]string, len(paths))
	for n, p := range paths {
		specs[n] = ":(top,literal)" + p
		if _, folder := i.folders[p]; folder && !strings.HasSuffix(p, "/") {
			specs[n] += "/"
		}
	}
	return specs
}

// addIntent adds an entry without content for each file that is at or under the
// named paths, not in the index and not ignored. It returns what it changed, also
// with an error, since an add that fails on one path has made entries for the
// others.
func (g *CLI) addIntent(ctx context.Context, root string, paths []string) (intent, error) {
	made := intent{folders: map[string]struct{}{}}
	before, err := g.entries(ctx, root)
	if err != nil {
		return made, err
	}
	var files []string
	for _, p := range paths {
		info, err := os.Lstat(filepath.Join(root, p))
		switch {
		// ENOTDIR says that a folder on the way is now a file.
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			continue
		case err != nil:
			return made, errors.Wrap(err, "looking for a path to commit")
		}
		name := strings.TrimSuffix(p, "/")
		listed := before[name]
		// The entry of a submodule is its folder, and a file has its entry.
		folder := info.IsDir() && (len(listed) == 0 || listed[0].mode != fileModeGitlink)
		switch {
		case folder:
			made.folders[p] = struct{}{}
			// git add changes the entries that are there when it is given a
			// folder, so it is given the new files alone.
			out, err := g.run(ctx, command{dir: root, literal: true, args: []string{
				"ls-files", "-z", "--others", "--exclude-standard", "--full-name", "--", name + "/",
			}})
			if err != nil {
				return made, err
			}
			files = append(files, records(out.stdout)...)
		// A slash after a file matches nothing to add, and git add would take out
		// of the index what it held there as a folder.
		case len(listed) == 0 && name == p:
			files = append(files, p)
		}
	}
	for name, stages := range before {
		named := slices.ContainsFunc(paths, func(p string) bool {
			p = strings.TrimSuffix(p, "/")
			return name == p || strings.HasPrefix(name, p+"/")
		})
		marked := strings.EqualFold(string(stages[0].tag), string(indexTagSkipWorktree))
		if _, err := os.Lstat(filepath.Join(root, name)); named && marked && err == nil {
			made.skipped = append(made.skipped, name)
		}
	}
	slices.Sort(made.skipped)
	slices.Sort(files)
	files = slices.Compact(files)
	if len(files) == 0 {
		return made, nil
	}
	if err := g.keepsIntents(ctx, root, before, files); err != nil {
		return made, err
	}

	specs := make([]string, len(files))
	for n, p := range files {
		specs[n] = ":(top,literal)" + p
	}
	_, addErr := g.run(ctx, command{
		dir: root, writes: true, stdin: zeroed(specs),
		args: []string{"add", "--intent-to-add", "--sparse", "--pathspec-from-file=-", "--pathspec-file-nul"},
	})
	after, err := g.entries(context.WithoutCancel(ctx), root)
	if err != nil {
		return made, errors.WithMessage(errors.Join(addErr, err), "what was added to the index is not known")
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			made.added = append(made.added, name)
		}
	}
	for name, stages := range before {
		if _, ok := after[name]; !ok {
			made.dropped = append(made.dropped, stages...)
		}
	}
	slices.Sort(made.added)
	return made, addErr
}

// keepsIntents refuses files whose entries would take the place of one that was
// added with intent, as a file under a folder does where the file of that entry
// was. Git cannot put the intent back without the file.
func (g *CLI) keepsIntents(ctx context.Context, root string, before map[string][]entry, files []string) error {
	var replaced []string
	for name := range before {
		if slices.ContainsFunc(files, func(f string) bool {
			return strings.HasPrefix(f, name+"/") || strings.HasPrefix(name, f+"/")
		}) {
			replaced = append(replaced, name)
		}
	}
	if len(replaced) == 0 {
		return nil
	}
	slices.Sort(replaced)
	// The two answers differ for the entries that only have the intent. No paths
	// are given, since a folder can hold more than fit in the arguments.
	var answers [2]map[string]string
	for n, seen := range []string{"--ita-visible-in-index", "--ita-invisible-in-index"} {
		out, err := g.run(ctx, command{dir: root, args: []string{
			"diff-index", "--cached", "--no-renames", "-z", "--name-status", seen, "HEAD", "--",
		}})
		if err != nil {
			return err
		}
		answers[n] = map[string]string{}
		list := records(out.stdout)
		for i := 0; i+1 < len(list); i += 2 {
			answers[n][list[i+1]] = list[i]
		}
	}
	intended := slices.DeleteFunc(replaced, func(name string) bool { return answers[0][name] == answers[1][name] })
	if len(intended) > 0 {
		return errors.New("the commit would take the place of an entry that only has the intent to add: " +
			quoted(intended) + ". Add its content or reset it first")
	}
	return nil
}

// entries returns the entries of the index by path. An unmerged path has one for
// each side.
func (g *CLI) entries(ctx context.Context, root string) (map[string][]entry, error) {
	out, err := g.run(ctx, command{dir: root, args: []string{"ls-files", "-z", "-v", "-s", "--full-name"}})
	if err != nil {
		return nil, err
	}
	list, err := parseEntries(records(out.stdout))
	if err != nil {
		return nil, err
	}
	found := make(map[string][]entry, len(list))
	for _, e := range list {
		found[e.path] = append(found[e.path], e)
	}
	return found, nil
}

// unstage undoes what addIntent did, so that a commit that was not made leaves
// the index with the entries it had. It returns cause, and says which entries it
// could not put right.
func (g *CLI) unstage(ctx context.Context, root string, made intent, cause error) error {
	if len(made.added) > 0 {
		_, err := g.run(ctx, command{
			dir: root, writes: true, stdin: zeroed(made.added),
			args: []string{"update-index", "--force-remove", "-z", "--stdin"},
		})
		if err != nil {
			return errors.WithMessage(cause, "these stay in the index as to be added: "+quoted(made.added))
		}
	}
	if len(made.dropped) > 0 {
		if err := g.putBack(ctx, root, made.dropped); err != nil {
			var names []string
			for _, e := range made.dropped {
				names = append(names, e.path)
			}
			slices.Sort(names)
			return errors.WithMessage(
				cause,
				"these are not in the index as they were: "+quoted(slices.Compact(names)),
			)
		}
	}
	return cause
}

// putBack writes the entries to the index again, with their marks.
func (g *CLI) putBack(ctx context.Context, root string, entries []entry) error {
	var lines, skipped, assumed []string
	for _, e := range entries {
		lines = append(lines, string(e.mode)+" "+e.id+" "+string(e.stage)+"\t"+e.path)
		// The tag of a skip-worktree entry is S, and it is in lower case for an
		// assume-unchanged one.
		if strings.EqualFold(string(e.tag), string(indexTagSkipWorktree)) {
			skipped = append(skipped, e.path)
		}
		if string(e.tag) != strings.ToUpper(string(e.tag)) {
			assumed = append(assumed, e.path)
		}
	}
	for _, step := range []struct {
		option string
		lines  []string
	}{
		{option: "--index-info", lines: lines}, {option: "--skip-worktree", lines: skipped}, {option: "--assume-unchanged", lines: assumed},
	} {
		if len(step.lines) == 0 {
			continue
		}
		args := []string{"update-index", "-z", step.option}
		if step.option != "--index-info" {
			args = []string{"update-index", step.option, "-z", "--stdin"}
		}
		if _, err := g.run(ctx, command{dir: root, writes: true, stdin: zeroed(step.lines), args: args}); err != nil {
			return err
		}
	}
	return nil
}

// lockNote says that the index is locked, when it is. Git removes its lock when
// it gets SIGTERM. A lock that is left can belong to another git process, so
// Ratchet never removes one.
func (g *CLI) lockNote(ctx context.Context, root string) string {
	index, err := g.line(context.WithoutCancel(ctx), root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return ""
	}
	lock := index + ".lock"
	if _, err := os.Lstat(lock); err != nil {
		return ""
	}
	return lock + " exists, and Ratchet did not remove it, because another git process may hold it. " +
		"Remove it once no git process is working in this repository"
}

func (g *CLI) withLockNote(ctx context.Context, root string, err error) error {
	if note := g.lockNote(ctx, root); note != "" {
		return errors.WithMessage(err, note)
	}
	return err
}
