package scope

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
)

// maxNear is how many paths a refusal offers for a name with no match (DIS-3).
const maxNear = 5

// Plan returns the plan in the scope that the name is for (DIS-3).
func (l *Listing) Plan(name string) (*Found, error) {
	matches, err := l.match(name)
	switch {
	case err != nil:
		return nil, err
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		return nil, l.ambiguousNameError(name, matches)
	}
	return nil, l.noMatchError(name)
}

// Name returns a name that Plan takes for this plan alone, for output to show:
// a path within the scope where one does, and else its absolute path.
func (l *Listing) Name(f *Found) string {
	for _, within := range f.paths {
		// A name that starts with - would be read as a flag.
		if strings.HasPrefix(within, "-") {
			continue
		}
		if matches, err := l.match(within); err == nil && len(matches) == 1 && matches[0] == f {
			return within
		}
	}
	return f.File
}

func (l *Listing) inScope() []*Found {
	return where(l.Plans, func(f *Found) bool { return f.InScope })
}

// match returns the plans of the first kind of name in DIS-3 that has any.
func (l *Listing) match(name string) ([]*Found, error) {
	// An empty name is a prefix of every path.
	if name == "" {
		return nil, nil
	}
	plans := l.inScope()
	if matches := matchID(plans, name); len(matches) > 0 {
		return matches, nil
	}
	if matches := matchPath(plans, name); len(matches) > 0 {
		return matches, nil
	}
	if matches, err := l.matchFile(plans, name); err != nil || len(matches) > 0 {
		return matches, err
	}
	if matches := matchBase(plans, name); len(matches) > 0 {
		return matches, nil
	}
	return matchPrefix(plans, name), nil
}

// matchScope is match without a path from the working directory.
func matchScope(plans []*Found, name string) []*Found {
	if name == "" {
		return nil
	}
	for _, kind := range []func([]*Found, string) []*Found{matchID, matchPath, matchBase, matchPrefix} {
		if matches := kind(plans, name); len(matches) > 0 {
			return matches
		}
	}
	return nil
}

func where(plans []*Found, matches func(f *Found) bool) []*Found {
	return slices.DeleteFunc(slices.Clone(plans), func(f *Found) bool { return !matches(f) })
}

func matchID(plans []*Found, name string) []*Found {
	if !plan.IsID(name) {
		return nil
	}
	return where(plans, func(f *Found) bool { return f.plan.ScopeID() == name })
}

// withPath returns the plans with a path that matches.
func withPath(plans []*Found, matches func(within string) bool) []*Found {
	return where(plans, func(f *Found) bool { return slices.ContainsFunc(f.paths, matches) })
}

// called returns the plans that have the name as of() writes their path: those
// that have it exactly, and else those that have it without .md.
func called(plans []*Found, name string, of func(within string) string) []*Found {
	exact := withPath(plans, func(within string) bool { return of(within) == name })
	if len(exact) > 0 {
		return exact
	}
	return withPath(plans, func(within string) bool {
		p := of(within)
		return isMarkdown(p) && p[:len(p)-len(".md")] == name
	})
}

func matchPath(plans []*Found, name string) []*Found {
	return called(plans, name, func(within string) string { return within })
}

func matchBase(plans []*Found, name string) []*Found {
	return called(plans, name, path.Base)
}

func matchPrefix(plans []*Found, name string) []*Found {
	return withPath(plans, func(within string) bool {
		return strings.HasPrefix(within, name) || strings.HasPrefix(path.Base(within), name)
	})
}

// matchFile returns the plan at a path from the working directory. Any file
// there is a match of this kind, so one that is not a plan of the scope is
// refused.
func (l *Listing) matchFile(plans []*Found, name string) ([]*Found, error) {
	file := atFolder(l.dir, name)
	info, err := os.Stat(file)
	switch {
	// A name too long to be a file's can still be a prefix.
	case absent(err) || errors.Is(err, syscall.ENAMETOOLONG):
		return nil, nil
	case err != nil:
		return nil, unreadable(file, err)
	case info.IsDir():
		return nil, nil
	}
	// The same file, by whatever path: a link, "..", or an absolute one.
	if matches := where(plans, func(f *Found) bool { return os.SameFile(f.info, info) }); len(matches) > 0 {
		return matches[:1], nil
	}
	// This refuses a pipe or a device, which plan init cannot make a plan of.
	content, _, err := readPlan(file)
	if err != nil {
		return nil, unreadable(file, err)
	}
	if !plan.Parse(content).IsPlan {
		return nil, notAPlanError(name, file, l.flags)
	}
	return nil, &api.Refusal{
		Code:    api.CodeNoMatch,
		Message: name + " " + l.whyNotInScope(file) + "; name a plan that the list command shows",
		Fix:     []string{"ratchet list" + l.flags},
		Path:    file,
	}
}

// whyNotInScope says why a plan at the path is not one of the scope's.
func (l *Listing) whyNotInScope(file string) string {
	folder, base := filepath.Split(file)
	file = filepath.Join(realPath(folder), base)
	for _, root := range l.folders {
		below, found := strings.CutPrefix(file, root+string(filepath.Separator))
		switch {
		case !found:
		case !isMarkdown(base):
			return "is not in the scope: a folder search reads only files whose names end in .md"
		case slices.ContainsFunc(strings.Split(filepath.Dir(below), string(filepath.Separator)), hidden):
			return `is not in the scope: it is under a folder whose name starts with ".", which a folder search passes over`
		}
	}
	return "is outside the scope"
}

// hidden reports the name of a folder that a search passes over.
func hidden(folder string) bool {
	return folder != "." && strings.HasPrefix(folder, ".")
}

// notAPlanError refuses a file that is not a plan (FMT-1).
func notAPlanError(name, file, flags string) error {
	argument := name
	if strings.HasPrefix(argument, "-") {
		argument = "./" + argument
	}
	return &api.Refusal{
		Code:    api.CodeNotAPlan,
		Message: name + ` is not a plan: its front matter has no "ratchet" key`,
		Fix:     []string{"ratchet plan init " + Quote(argument) + flags},
		Path:    file,
	}
}

// items returns the plans as a refusal names them.
func (l *Listing) items(plans []*Found) (items []api.Item, names string) {
	var all []string
	for _, f := range plans {
		name := l.Name(f)
		items = append(items, api.Item{ID: f.plan.ScopeID(), Title: f.plan.Title, Path: name})
		all = append(all, name)
	}
	return items, strings.Join(all, ", ")
}

func (l *Listing) ambiguousNameError(name string, matches []*Found) error {
	items, names := l.items(matches)
	// One plan ID in each of the matches is a plan that was copied, which no
	// other name for it would make workable (ID-2).
	if id := matches[0].plan.ScopeID(); id == name && plan.IsID(id) {
		return &api.Refusal{
			Code: api.CodeDuplicatePlanID,
			Message: fmt.Sprintf("%d files have the plan ID %s: %s; in the copy, delete the plan key and the Record "+
				"section, set every checkbox to [ ] and run ratchet plan init on it", len(matches), id, names),
			Fix:   []string{"ratchet list" + l.flags},
			Items: items,
		}
	}
	return &api.Refusal{
		Code:    api.CodeAmbiguous,
		Message: fmt.Sprintf("%q names %d plans: %s; name one by its path or plan ID", name, len(matches), names),
		Fix:     []string{"ratchet list" + l.flags},
		Items:   items,
	}
}

// noMatchError refuses a name, and offers plans of the scope that have it in their
// path. Case is ignored here, where nothing is chosen.
func (l *Listing) noMatchError(name string) error {
	var near []*Found
	if name != "" {
		folded := strings.ToLower(name)
		near = withPath(l.inScope(), func(within string) bool { return strings.Contains(strings.ToLower(within), folded) })
	}
	items, names := l.items(near[:min(len(near), maxNear)])
	message := fmt.Sprintf("no plan in the scope is named %q", name)
	if names != "" {
		message += "; these have it in their path: " + names
	}
	return &api.Refusal{
		Code:    api.CodeNoMatch,
		Message: message,
		Fix:     []string{"ratchet list" + l.flags},
		Items:   items,
	}
}

// WithID returns what output calls each plan that has the plan ID.
func (l *Listing) WithID(id string) []string {
	var names []string
	for _, f := range l.Plans {
		if f.plan.ScopeID() == id {
			names = append(names, l.Name(f))
		}
	}
	return names
}

// Searched names where the plans of the scope were looked for, for a refusal
// that found none there (ORD-9).
func (l *Listing) Searched() string {
	switch l.Kind {
	case KindPlan:
		return "the plans read for --plan"
	case KindFolder:
		return "the folder " + strings.Join(l.folders, ", ")
	}
	return "the folders " + strings.Join(l.folders, ", ")
}
