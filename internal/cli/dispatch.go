package cli

import (
	"context"
	"io"
	"slices"
	"strings"

	urfave "github.com/urfave/cli/v3"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/term"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// dispatch builds the command tree and runs the command that was checked.
func dispatch(ctx context.Context, p Process, in *invocation) ([]error, error) {
	var warnings []error
	if replacement := in.command.replacement; replacement != "" {
		warnings = append(warnings, errors.New("ratchet "+in.command.name+" is retired. Use "+replacement))
	}
	tree := &urfave.Command{
		Name: "ratchet", HideHelp: true, HideVersion: true,
		// The library prints nothing: help and errors are written here.
		Writer: io.Discard, ErrWriter: io.Discard,
		ExitErrHandler: func(context.Context, *urfave.Command, error) {},
	}
	for _, c := range commands {
		words := strings.Fields(c.name)
		parent := tree
		for _, word := range words[:len(words)-1] {
			parent = child(parent, word)
		}
		sub := child(parent, words[len(words)-1])
		sub.Action = func(_ context.Context, parsed *urfave.Command) error {
			found, err := act(ctx, p, in, parsed)
			for _, w := range found {
				warnings = append(warnings, errors.New(w))
			}
			return err
		}
		for _, f := range slices.Concat(globalFlags, c.flags) {
			if f.value == "" {
				sub.Flags = append(sub.Flags, &urfave.BoolFlag{Name: f.name})
			} else {
				sub.Flags = append(sub.Flags, &urfave.StringFlag{Name: f.name})
			}
		}
	}
	err := tree.Run(ctx, in.words())
	return warnings, err //nolint:wrapcheck // The action's error is wrapped where it was made.
}

// child returns the command of that name below the parent, and adds it when it
// is not there.
func child(parent *urfave.Command, name string) *urfave.Command {
	for _, c := range parent.Commands {
		if c.Name == name {
			return c
		}
	}
	added := &urfave.Command{Name: name, HideHelp: true}
	parent.Commands = append(parent.Commands, added)
	return added
}

// view is what a command prints.
type view struct {
	// document is printed with --json, and text without.
	document any
	text     page
	warnings []string
	// failed makes the command exit 1 once the view is printed, and failures
	// are then printed too.
	failed   bool
	failures []error
}

// errFindings is the end of a check that found something, which its output has
// already said.
var errFindings = errors.New("the check found problems")

// failures are what a command could not do, after it printed what it could.
type failures []error

func (f failures) Error() string {
	messages := make([]string, len(f))
	for i, err := range f {
		messages[i] = err.Error()
	}
	return strings.Join(messages, "; ")
}

// act runs one command and prints its view.
func act(ctx context.Context, p Process, in *invocation, parsed *urfave.Command) ([]string, error) {
	q := scope.Request{
		Dir: p.Dir, Env: p.Env, Plan: parsed.String(flagPlan), Folder: parsed.String(flagDir),
		Workspace: parsed.String(flagWorkspace),
	}
	e := engine.Engine{Git: p.git}
	if state := scope.StateDir(p.Env); state != "" {
		e.RunLocks = &engine.RunLocks{Dir: state}
	}
	v, err := show(ctx, p, e, q, in.command.name, parsed)
	if err != nil {
		return nil, err
	}
	if parsed.Bool(flagJSON) {
		err = writeJSON(p, v.document)
	} else {
		terminal := term.IsTerminal(p.Stdout)
		err = write(p, v.text.render(terminal, terminal && !noColor(p.Env)))
	}
	switch {
	case err != nil:
	case len(v.failures) > 0:
		err = failures(v.failures)
	case v.failed:
		err = errFindings
	}
	return v.warnings, err
}

func show(
	ctx context.Context, p Process, e engine.Engine, q scope.Request, command string, parsed *urfave.Command,
) (view, error) {
	name := parsed.Args().First()
	switch {
	case strings.HasPrefix(command, "workspace "):
		return settingsView(ctx, p, e, q, command, parsed)
	case command == commandGate:
		return gateView(ctx, p, e, q, parsed)
	case command == commandPlanInit:
		changed, err := e.Init(ctx, q, name, parsed.String(flagTitle))
		if err != nil {
			return view{}, err
		}
		return shownChange(e, q, changed, parsed.Bool(flagJSON), command == commandStart), nil
	case command == commandAck:
		args := parsed.Args().Slice()
		return closeView(ctx, p, e, q, args[0], args[1:], parsed)
	case appendEvent(command) != "":
		changed, err := e.Append(ctx, q, engine.Append{
			Event:  appendEvent(command),
			Target: name,
			Reason: parsed.String(flagMessage),
			Caller: caller(p, parsed.String(flagBy), parsed.String(flagVia)),
		})
		if err != nil {
			return view{}, err
		}
		return shownChange(e, q, changed, parsed.Bool(flagJSON), command == commandStart), nil
	case command == commandDone && closesStep(parsed.Args().Slice()):
		return closeView(ctx, p, e, q, engine.SplitIDs(parsed.Args().Slice())[0], nil, parsed)
	case changesTodos(command):
		changed, err := e.ChangeTodos(ctx, q, engine.TodoChange{
			Verb: verbs[command], IDs: parsed.Args().Slice(), Reason: parsed.String(flagMessage),
			Caller:     caller(p, parsed.String(flagBy), parsed.String(flagVia)),
			OutOfOrder: command == commandStart && parsed.Bool(flagOutOfOrder),
		})
		if err != nil {
			return view{}, err
		}
		return shownChange(e, q, changed, parsed.Bool(flagJSON), command == commandStart), nil
	case command == commandCheck:
		check, err := e.Check(ctx, q, parsed.Args().Slice())
		if err != nil {
			return view{}, err
		}
		return view{
			document: check.Findings, text: checkPage(check), warnings: check.Notices,
			failed: len(check.Findings.Findings) > 0, failures: check.Failures,
		}, nil
	case command == commandLog:
		log, err := e.Log(q, name)
		if err != nil {
			return view{}, err
		}
		return view{document: log.Log, text: logPage(log), warnings: log.Notices}, nil
	case parsed.Args().Present():
		detail, err := e.Detail(q, name)
		if err != nil {
			return view{}, err
		}
		text := detailPage(detail)
		if !parsed.Bool(flagJSON) {
			text.add("", plain("next: "+nextHint(detail, hintContext{})))
		}
		return view{document: detail.Detail, text: text, warnings: detail.Notices}, nil
	}
	overview, err := e.Overview(q, engine.Filter{
		All: parsed.Bool(flagAll), Group: parsed.String(flagGroup), Priority: plan.Priority(parsed.String(flagPriority)),
	})
	if err != nil {
		return view{}, err
	}
	text := overviewPage(overview)
	if !parsed.Bool(flagJSON) {
		hint := "ratchet list <plan>" + overview.Flags + " for a plan's detail"
		if len(overview.InProgress) > 0 {
			hint = "finish the todos in progress with ratchet done or open them again with ratchet reset"
		}
		text.add("", plain("next: "+hint))
	}
	return view{document: overview.Overview, text: text, warnings: overview.Notices}, nil
}

// noColor reports a NO_COLOR that is set and not empty.
func noColor(env []string) bool {
	value := ""
	for _, v := range env {
		if set, found := strings.CutPrefix(v, "NO_COLOR="); found {
			value = set
		}
	}
	return value != ""
}

// git is the git of the process, found on its PATH when it is first needed.
func (p Process) git() (git.Git, error) {
	if p.Git != nil {
		return p.Git, nil
	}
	found, err := git.New(git.Config{Env: p.Env, TempDir: p.TempDir})
	if err != nil {
		return nil, errors.WithMessage(err, "finding git")
	}
	return found, nil
}

var verbs = map[string]engine.Verb{
	commandStart: engine.VerbStart, commandDone: engine.VerbDone,
	commandSkip: engine.VerbSkip, commandReset: engine.VerbReset,
}
