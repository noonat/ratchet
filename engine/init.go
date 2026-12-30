package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// Changed is what a command that changes plans did.
type Changed struct {
	// Results lists the outcomes of the requested changes.
	api.Results
	// Notices are warnings for standard error.
	Notices []string
	// Unchanged marks each result for which nothing was to be written.
	Unchanged []bool
	// Appended is the event of plan append, and "" for any other command.
	Appended plan.Event
}

// Init makes the file at a path a plan (ID-1), and creates one that is not
// there, with the title if it is not "". It needs no scope. What stops it
// before the file is read is returned as an error, and what the file is refused
// for is the error of its result.
func (e Engine) Init(ctx context.Context, q scope.Request, written, title string) (*Changed, error) {
	target, err := scope.NewTarget(q.Dir, written)
	if err != nil {
		return nil, err
	}
	r, workspace, err := e.openAny(q)
	if err != nil {
		return nil, err
	}
	if isSettings(q, target) {
		return nil, usageRefusal(written + " is a settings file of Ratchet, which the plan keys would break")
	}
	id, err := e.newPlanID(r)
	if err != nil {
		return nil, err
	}
	created, err := newPlan(id, title)
	if err != nil {
		return nil, err
	}

	var content []byte
	err = e.change(ctx, r, target.Path, true, func(before []byte) ([]byte, error) {
		var err error
		switch {
		// What was found before the lock is not what decides: the file can have
		// come or gone since.
		case before == nil && target.Exists:
			return nil, &api.Refusal{
				Code:    api.CodeNoSuchPath,
				Message: "the file was moved or removed while plan init waited for it, and nothing was written",
			}
		case before == nil && !scope.IsPlanName(target.File):
			return nil, usageRefusal(written + ": plan init creates only a file whose name ends in .md, " +
				"because a search of a folder reads no other")
		case before == nil:
			content = created
		case title != "":
			return nil, usageRefusal("--title is the title of a new file, and " + written +
				" is there already; leave the flag out, or edit the heading in the file")
		default:
			content, err = plan.AddPlanKeys(id).Apply(before)
		}
		return content, err
	})

	result := api.Result{ID: written, Kind: api.ItemKindPlan}
	changed := &Changed{Results: api.Results{Workspace: workspace}}
	if r != nil {
		changed.Notices = r.warnings
	}
	var refusal *api.Refusal
	switch {
	case errors.As(err, &refusal) && refusal.Code != api.CodeUsage:
		result.Plan, result.Error = r.name(target.File), refusal
		switch {
		// The message of a failed write begins with the absolute path, which
		// the text output then does not repeat.
		case refusal.Code == api.CodeIO:
		case refusal.Code == api.CodeUnreadablePlan:
			refusal.Message += "; correct the file and run plan init again"
			fallthrough
		case refusal.Path == "" || refusal.Path == target.Path:
			refusal.Path = target.Shown
		}
	case err != nil:
		return nil, err
	default:
		result.OK, result.PlanID = true, id
		entry := status.Set([]status.File{{Path: result.Plan, Content: content}})[0]
		if entry.Err == nil {
			result.After = &api.ItemState{Approval: entry.Approval.String(), Work: entry.Work.String()}
		}
		var note string
		result.Plan, note = e.listed(q, target)
		if note != "" {
			result.Notes = []string{note}
		}
	}
	changed.Results.Results = []api.Result{result}
	return changed, nil
}

// openAny is open for a command that runs without a scope, and then returns a
// nil reading. It also returns the workspace file's path.
func (e Engine) openAny(q scope.Request) (*reading, string, error) {
	r, err := e.open(q)
	var refusal *api.Refusal
	switch {
	case err == nil:
		return r, r.workspace(), nil
	case !errors.As(err, &refusal) || refusal.Code != api.CodeNoScope:
		return nil, "", err
	}
	workspace, err := scope.Find(q)
	if err != nil || workspace == nil {
		return nil, "", err
	}
	return nil, workspace.Path, nil
}

// isSettings reports a file that is read as settings: any ratchet.json, and
// the file of --workspace under whatever name it has. A workspace file that is
// found without the flag is a ratchet.json.
func isSettings(q scope.Request, target scope.Target) bool {
	for _, file := range []string{target.Path, target.File} {
		if strings.EqualFold(filepath.Base(file), scope.FileName) {
			return true
		}
	}
	if q.Workspace == "" {
		return false
	}
	named, err := scope.NewTarget(q.Dir, q.Workspace)
	if err != nil {
		return false
	}
	info, err := os.Stat(target.File)
	other, otherErr := os.Stat(named.File)
	return err == nil && otherErr == nil && os.SameFile(info, other)
}

// listed reads the scope again and returns what output calls the plan that was
// written, and why the list command does not show it, or "" when it does.
func (e Engine) listed(q scope.Request, target scope.Target) (name, note string) {
	r, workspace, err := e.openAny(q)
	if err != nil {
		return target.File, "it is not known whether ratchet list shows it, because the scope cannot be read: " + err.Error()
	}
	command := "ratchet list"
	var reasons, actions []string
	named := scope.IsPlanName(target.File)
	// elsewhere is set when no folder of the scope holds the file, so that one
	// has to be given.
	var elsewhere, underHidden bool
	switch r {
	case nil:
		why := "there is no scope"
		if workspace != "" {
			why += ", because " + workspace + " lists no folder of plans"
		}
		reasons, elsewhere = []string{why}, true
	default:
		if i := r.find(target.File); i >= 0 {
			return r.listing.Name(r.listing.Plans[i]), ""
		}
		command += r.listing.Flags()
		elsewhere, underHidden = r.listing.Unlisted(target.File)
		if elsewhere {
			reasons = append(reasons, "it is outside the scope")
		}
	}
	if underHidden {
		reasons = append(reasons, `it is under a folder whose name starts with "."`)
		actions = append(actions, `move it out of the folder whose name starts with "."`)
	}
	if !named {
		reasons = append(reasons, "its name does not end in .md")
		actions = append(actions, "rename it so that its name ends in .md")
	}
	if elsewhere {
		folder := scope.Quote(filepath.Dir(target.Shown))
		// --plan wins over a --dir given beside it.
		if r != nil && r.listing.Kind == scope.KindPlan {
			actions = append(actions, "use --dir "+folder+" in place of --plan")
		} else {
			actions = append(actions, "give --dir "+folder)
		}
	}
	// A file that a search should read and did not has no reason to give.
	if len(reasons) == 0 {
		return target.File, command + " does not show it"
	}
	return target.File, command + " does not show it: " + strings.Join(reasons, ", and ") + "; " +
		strings.Join(actions, ", and ")
}

// idTries is how often a random ID is drawn again because a plan of the scope
// has it, which with 2^32 IDs happens only with a broken source.
const idTries = 100

// newPlanID returns a random ID (ID-1) that no plan of the scope has, one that
// cannot be read included.
func (e Engine) newPlanID(r *reading) (string, error) {
	var used []string
	if r != nil {
		for _, entry := range r.entries {
			used = append(used, entry.Plan.ScopeID())
		}
	}
	random := e.Random
	if random == nil {
		random = rand.Reader
	}
	var drawn [4]byte
	for range idTries {
		if _, err := io.ReadFull(random, drawn[:]); err != nil {
			return "", errors.Wrap(err, "drawing a plan ID")
		}
		if id := "p-" + hex.EncodeToString(drawn[:]); !slices.Contains(used, id) {
			return id, nil
		}
	}
	return "", errors.New("every plan ID that was drawn is in the scope already")
}

// newPlan returns the content of a new plan: its front matter, and the title as
// the Markdown of a heading.
func newPlan(id, title string) ([]byte, error) {
	if strings.ContainsAny(title, "\r\n") {
		return nil, usageRefusal("--title has to be one line")
	}
	heading := ""
	if title != "" {
		heading = "# " + asHeading(title) + "\n"
	}
	content, err := plan.AddPlanKeys(id).Apply([]byte(heading))
	var refusal *api.Refusal
	switch {
	case errors.As(err, &refusal):
		return nil, usageRefusal("--title cannot be the text of a heading: " + refusal.Message)
	case err != nil:
		return nil, err
	}
	// Text such as "#" or blanks makes a heading with nothing in it.
	if title != "" && plan.Parse(content).Title == "" {
		return nil, usageRefusal("--title gives a heading with no text")
	}
	return content, nil
}

// asHeading escapes a title whose end CommonMark would take for the closing
// sequence of a heading: a run of # after a space or a tab.
func asHeading(title string) string {
	trimmed := strings.TrimRight(title, " \t")
	rest := strings.TrimRight(trimmed, "#")
	if rest == trimmed || rest == "" || !strings.ContainsAny(rest[len(rest)-1:], " \t") {
		return title
	}
	return rest + `\` + trimmed[len(rest):]
}

// usageRefusal is a mistake in what was asked, which the content of a file can
// show (AGC-5).
func usageRefusal(message string) *api.Refusal {
	return &api.Refusal{Code: api.CodeUsage, Message: message, Fix: []string{"ratchet --help"}}
}
