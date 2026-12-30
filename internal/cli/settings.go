package cli

import (
	"context"

	urfave "github.com/urfave/cli/v3"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/scope"
)

const (
	commandWorkspaceInit     = "workspace init"
	commandWorkspaceMap      = "workspace map"
	commandWorkspacePlans    = "workspace plans"
	commandWorkspaceCommits  = "workspace commits"
	commandWorkspaceApproval = "workspace approval"
	flagGlobal               = "global"
)

var globalSettingFlag = []flag{{name: flagGlobal, help: "write the user's defaults file"}}

var settingsCommands = []commandSpec{
	{name: commandWorkspaceInit, summary: "create a workspace file"},
	{name: commandWorkspaceMap, args: "<repo> <dir>", summary: "set a repository mapping", least: 2, most: 2},
	{name: commandWorkspacePlans, args: "<folder>", summary: "add a plans folder", least: 1, most: 1},
	{name: commandWorkspaceCommits, args: "<user|agent>", summary: "set who commits the work", least: 1, most: 1, flags: globalSettingFlag},
	{name: commandWorkspaceApproval, args: "<eyeball|none>", summary: "set how a run confirms approval", least: 1, most: 1, flags: globalSettingFlag},
}

func settingsView(ctx context.Context, p Process, e engine.Engine, q scope.Request, command string, parsed *urfave.Command) (view, error) {
	args := parsed.Args()
	change := engine.SettingsChange{
		Global: parsed.Bool(flagGlobal),
		Caller: caller(p, parsed.String(flagBy), parsed.String(flagVia)),
	}
	switch command {
	case commandWorkspaceInit:
		change.Init = true
	case commandWorkspaceMap:
		change.Key, change.Name, change.Value = "repos", args.Get(0), args.Get(1)
	case commandWorkspacePlans:
		change.Key, change.Value = "plans", args.First()
	case commandWorkspaceCommits:
		change.Key, change.Value = "commits", args.First()
	case commandWorkspaceApproval:
		change.Key, change.Value = "approval", args.First()
	}
	result, err := e.Settings(ctx, q, change)
	if err != nil {
		return view{}, err
	}
	var text page
	text.add("", plain("wrote "+result.Path))
	return view{document: result, text: text, warnings: result.Notices}, nil
}
