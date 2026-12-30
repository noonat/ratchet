package engine

import (
	"cmp"
	"context"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// needScope are the findings that depend on which other plans there are.
var needScope = []api.FindingCode{
	api.FindingCodeDependencyUnknown,
	api.FindingCodeDependencyCycle,
	api.FindingCodeDuplicatePlanID,
	api.FindingCodeGroupNearMatch,
}

// needAll are the findings that a plan which was not read could disprove.
var needAll = []api.FindingCode{api.FindingCodeDependencyUnknown, api.FindingCodeGroupNearMatch}

// reportable reports that a finding can be made from the plans that were read.
func reportable(in *scope.Inspection, code api.FindingCode) bool {
	switch {
	case in.Partial && slices.Contains(needAll, code):
		return false
	// Two plans that were given show that they have one ID, whatever the others
	// are.
	case code == api.FindingCodeDuplicatePlanID:
		return true
	}
	return in.HasScope || !slices.Contains(needScope, code)
}

// finishedFolders are the names of a folder that holds finished work (STA-8).
var finishedFolders = []string{"done", "finished"}

// Check is every problem in the files that were checked (AGC-22).
type Check struct {
	// Findings lists the problems found in the files that were checked.
	api.Findings
	// Notices are warnings for standard error.
	Notices []string
	// Failures are what could not be checked. The findings are still those of
	// the rest.
	Failures []error
}

// Check reports the problems of the scope, or of the paths given. It writes
// nothing.
func (e Engine) Check(ctx context.Context, q scope.Request, paths []string) (*Check, error) {
	in, err := scope.Inspect(q, paths)
	if err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(q.Dir)
	if err != nil {
		return nil, errors.Wrap(err, "reading the working directory")
	}
	l := in.Listing
	result := &Check{
		Findings: api.Findings{Findings: []api.Finding{}},
		Notices:  append(l.Warnings, in.Notices...),
		Failures: in.Failures,
	}
	add := func(path string, line int, code api.FindingCode, message string) {
		result.Findings.Findings = append(
			result.Findings.Findings,
			api.Finding{Path: path, Line: line, Code: code, Message: message},
		)
	}

	checkedPlan := false
	entries := l.Status()
	for i, found := range l.Plans {
		if !found.Checked {
			continue
		}
		checkedPlan = true
		for _, f := range entries[i].Findings {
			if reportable(in, f.Code) {
				add(found.Path, f.Line, f.Code, f.Message)
			}
		}
		if folder := finishedFolder(found, &entries[i]); folder != "" {
			add(found.Path, 0, api.FindingCodeOpenInDoneFolder, "the plan is open and is in the folder \""+folder+
				"\", which is for finished work; move it out of that folder")
		}
	}
	if !in.HasScope && checkedPlan {
		for _, code := range needScope {
			skipped := string(code)
			// The files given are still compared with each other.
			if code == api.FindingCodeDuplicatePlanID {
				skipped += " beyond the files given"
			}
			result.Notices = append(result.Notices, "skipped the check for "+skipped+", which needs the other plans: "+
				"give --plan <file> or --dir <folder>, or list folders as \"plans\" in the \"workspace\" object of a "+
				scope.FileName)
		}
	}

	if in.HasScope && in.Partial && checkedPlan {
		for _, code := range needAll {
			result.Notices = append(
				result.Notices,
				"skipped the check for "+string(code)+", because some of the scope could not be read",
			)
		}
	}

	for _, f := range in.Findings {
		add(scope.Shown(dir, f.File), f.Line, f.Code, f.Message)
	}
	for _, logs := range in.Logs {
		message, err := e.unignored(ctx, logs.Dir)
		if err != nil {
			result.Failures = append(result.Failures, err)
			continue
		}
		if message != "" {
			add(scope.Shown(dir, logs.File), logs.Line, api.FindingCodeLogsNotIgnored, message)
		}
	}

	slices.SortStableFunc(result.Findings.Findings, func(a, b api.Finding) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line))
	})
	return result, nil
}

// finishedFolder returns the name of a folder for finished work that holds an
// open plan, and "" when none does. The folders looked at are the searched one
// and those below it.
func finishedFolder(found *scope.Found, e *status.Entry) string {
	if e.Err != nil || e.Work == status.WorkFinished || e.Work == status.WorkParked {
		return ""
	}
	folders := append([]string{filepath.Base(found.Root)}, strings.Split(path.Dir(found.Within), "/")...)
	for _, folder := range folders {
		if slices.Contains(finishedFolders, folder) {
			return folder
		}
	}
	return ""
}

// unignored says that a logs folder is inside a repository that would show its
// files, and returns "" for one that is not. A gate run writes into it, which
// changes the fingerprint each time (DIS-4).
func (e Engine) unignored(ctx context.Context, logs string) (string, error) {
	root := scope.WorkTreeRoot(logs)
	if root == "" {
		return "", nil
	}
	below, err := filepath.Rel(root, logs)
	if err != nil {
		return "", errors.Wrapf(err, "finding %s below %s", logs, root)
	}
	below = filepath.ToSlash(below)
	switch first, _, _ := strings.Cut(below, "/"); first {
	case ".":
		return `"workspace.logs" is the root of the repository at ` + root + "; give a folder that git ignores", nil
	// Git's own folder is in no work tree's files.
	case ".git":
		return "", nil
	}
	if e.Git == nil {
		return "", errors.New("no git was given to ask about the logs folder")
	}
	g, err := e.Git()
	if err != nil {
		return "", err
	}
	ignored, err := g.Ignored(ctx, root, below+"/")
	if err != nil {
		return "", errors.WithMessage(err, "asking git about the logs folder "+logs)
	}
	if ignored {
		return "", nil
	}
	return `"workspace.logs" is ` + logs + ", which git does not ignore in the repository at " + root +
		"; add it to .gitignore or .git/info/exclude, or give a folder outside the repository", nil
}
