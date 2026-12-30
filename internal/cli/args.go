package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/plan"
)

// The names of the flags.
const (
	flagPlan      = "plan"
	flagDir       = "dir"
	flagWorkspace = "workspace"
	flagJSON      = "json"
	flagBy        = "by"
	flagVia       = "via"
	flagMessage   = "message"
	flagAll       = "all"
	flagGroup     = "group"
	flagPriority  = "priority"
	flagHelp      = "help"
	flagTitle     = "title"
	// flagOutOfOrder is in no help and in no message: an agent that reads of it
	// is likely to use it (ORD-4).
	flagOutOfOrder = "out-of-order"
)

// flag is a flag that a command takes.
type flag struct {
	name string
	// short is the one-letter form, and empty with none.
	short string
	// value names what the flag takes, and is empty for one that takes nothing.
	value string
	help  string
	// hidden leaves the flag out of the help, and its name out of messages.
	hidden bool
}

// globalFlags are those that every command takes (AGC-4).
var globalFlags = []flag{
	{name: flagPlan, value: "<file>", help: "the scope is one plan file"},
	{name: flagDir, value: "<folder>", help: "the scope is a folder of plans"},
	{name: flagWorkspace, value: "<file>", help: "the scope is the workspace file named"},
	{name: flagJSON, help: "print JSON in place of text"},
	{name: flagBy, value: "<user|agent>", help: "who ran the command"},
	{name: flagVia, value: "<name>", help: "the tool that ran the command for someone"},
	{name: flagMessage, short: "m", value: "<text>", help: "the reason or note that a row carries"},
	{name: flagHelp, help: "print this help"},
}

// commandSpec is one command of the tree.
type commandSpec struct {
	name    string
	args    string
	summary string
	// replacement is the command to print when this command is retired.
	replacement string
	// least and most are how many arguments it takes.
	least int
	most  int
	// flags are those of the command alone.
	flags []flag
}

const (
	commandList  = "list"
	commandLog   = "log"
	commandCheck = "check"
	commandGate  = "gate"
	// A command of two words is named by both.
	commandPlanInit = "plan init"
	commandStart    = "start"
	commandDone     = "done"
	commandSkip     = "skip"
	commandReset    = "reset"
	// The commands of plan append are named by these words and the event.
	commandPlanAppendPrefix = "plan append "
	// commandAck takes names after its step, and can close it.
	commandAck = commandPlanAppendPrefix + "ack"
)

// anyNumber is the most arguments of a command that takes as many as are given.
const anyNumber = -1

var commands = slices.Concat([]commandSpec{
	{name: commandList, args: "[<plan>]", summary: "show every plan of the scope, or one in detail", most: 1, flags: []flag{
		{name: flagAll, help: "show the finished and the parked plans too"},
		{name: flagGroup, value: "<name>", help: "show one group's plans"},
		{name: flagPriority, value: "<level>", help: "show this priority and those above it"},
	}},
	{name: commandLog, args: "<plan>", summary: "print every row of a plan's record", least: 1, most: 1},
	{name: commandPlanInit, args: "<path>", summary: "make a file a plan, creating one that is not there", least: 1, most: 1, flags: []flag{
		{name: flagTitle, value: "<text>", help: "the title of a new file"},
	}},
}, appendCommands(), []commandSpec{
	{
		name: commandStart, args: "<id>...", summary: "start todos, or every open todo of steps", least: 1,
		most: anyNumber, flags: []flag{{name: flagOutOfOrder, hidden: true}},
	},
	{
		name: commandDone, args: "<step>|<todo>...", summary: "finish todos, or close a step", least: 1,
		most: anyNumber,
	},
	{name: commandSkip, args: "<todo>...", summary: "close todos without doing them, with -m", least: 1, most: anyNumber},
	{name: commandReset, args: "<todo>...", summary: "open todos again", least: 1, most: anyNumber},
	{name: commandGate, args: "<step>", summary: "run a step's gate, and close nothing", least: 1, most: 1},
	{name: commandCheck, args: "[<path>...]", summary: "report every problem, and fail on any", most: anyNumber},
}, settingsCommands)

// appendCommands are the commands of plan append, one for each event.
func appendCommands() []commandSpec {
	of := func(event plan.Event, args, summary string) commandSpec {
		return commandSpec{
			name:    commandPlanAppendPrefix + string(event),
			args:    args,
			summary: summary,
			least:   1,
			most:    1,
		}
	}
	return []commandSpec{
		of(plan.EventReady, "<plan>", "mark a plan ready"),
		of(plan.EventUnready, "<plan>", "take the ready mark back, with an optional -m"),
		of(plan.EventPark, "<plan>", "set a plan aside, with -m"),
		of(plan.EventUnpark, "<plan>", "take a parked plan up again, with an optional -m"),
		of(plan.EventBlock, "<step>", "say that a step is blocked, with -m"),
		of(plan.EventUnblock, "<step>", "say that a step is not blocked, with an optional -m"),
		of(plan.EventReopen, "<step>", "open a closed step again, with -m"),
		{
			name:    commandAck,
			args:    "<step> <name>...",
			summary: "give a step's acks, the last of which closes it",
			least:   2,
			most:    anyNumber,
		},
	}
}

// appendEvent returns the event of a command of plan append, and "" for any
// other command.
func appendEvent(command string) plan.Event {
	event, found := strings.CutPrefix(command, commandPlanAppendPrefix)
	if !found {
		return ""
	}
	return plan.Event(event)
}

// commandAt returns the command that the arguments begin with, and how many of
// them are its words.
func commandAt(args []string) (c commandSpec, words int, found bool) {
	for _, c := range commands {
		names := strings.Fields(c.name)
		if len(args) >= len(names) && slices.Equal(args[:len(names)], names) {
			return c, len(names), true
		}
	}
	return commandSpec{}, 0, false
}

// isCommandWord reports the first word of a command.
func isCommandWord(word string) bool {
	return slices.ContainsFunc(commands, func(c commandSpec) bool { return strings.Fields(c.name)[0] == word })
}

// under returns the words that follow the given ones in the commands that
// begin with them, each once.
func under(words string) []string {
	var next []string
	for _, c := range commands {
		if rest, found := strings.CutPrefix(c.name, words+" "); found {
			word, _, _ := strings.Cut(rest, " ")
			if !slices.Contains(next, word) {
				next = append(next, word)
			}
		}
	}
	return next
}

// invocation is a command line that was checked.
type invocation struct {
	command commandSpec
	// flags hold each flag given by its name, and "" for one with no value.
	flags map[string]string
	args  []string
}

func (in *invocation) has(name string) bool {
	_, found := in.flags[name]
	return found
}

// words returns the invocation with each part written so that it can be read in
// one way only.
func (in *invocation) words() []string {
	words := append([]string{"ratchet"}, strings.Fields(in.command.name)...)
	for _, f := range slices.Concat(globalFlags, in.command.flags) {
		value, given := in.flags[f.name]
		switch {
		case !given:
		case f.value == "":
			words = append(words, "--"+f.name)
		default:
			words = append(words, "--"+f.name+"="+value)
		}
	}
	return append(append(words, "--"), in.args...)
}

// usageError is a mistake in the command line (AGC-5).
func usageError(format string, args ...any) error {
	return &api.Refusal{Code: api.CodeUsage, Message: fmt.Sprintf(format, args...), Fix: []string{"ratchet --help"}}
}

// parse checks the arguments before the library that dispatches them sees
// them, because it accepts a flag before the last command word and takes what
// it does not know for an argument.
func parse(args []string) (*invocation, error) {
	if len(args) == 0 {
		return nil, usage(args)
	}
	c, words, found := commandAt(args)
	if !found {
		return group(args)
	}
	in := &invocation{command: c, flags: map[string]string{}}
	for i := words; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			in.args = append(in.args, args[i+1:]...)
			i = len(args)
		case len(arg) < 2 || arg[0] != '-':
			in.args = append(in.args, arg)
		default:
			name, value, hasValue := strings.Cut(arg, "=")
			f, known := flagOf(c, name)
			switch {
			case !known && name == "--"+flagOutOfOrder:
				return nil, usageError("%s does not take one of the flags given", c.name)
			case !known:
				return nil, usageError("unknown flag %q", name)
			case f.value == "" && hasValue && f.hidden:
				return nil, usageError("one of the flags given takes no value")
			case f.value == "" && hasValue:
				return nil, usageError("--%s takes no value", f.name)
			case f.value != "" && !hasValue:
				if i++; i == len(args) {
					return nil, usageError("--%s needs a value", f.name)
				}
				value = args[i]
			}
			if f.value != "" && value == "" {
				return nil, usageError("--%s is empty; give it a value or leave it out", f.name)
			}
			switch {
			case in.has(f.name) && f.hidden:
				return nil, usageError("one of the flags is given twice")
			case in.has(f.name):
				return nil, usageError("--%s is given twice", f.name)
			}
			in.flags[f.name] = value
		}
	}
	return in, in.check()
}

// group checks arguments that begin with no command. The words that begin
// commands of more words take --help alone, and list their help.
func group(args []string) (*invocation, error) {
	if slices.ContainsFunc(args, isHiddenFlag) {
		return nil, usageError(misplacedFlag)
	}
	words, next := 0, []string(nil)
	for words < len(args) {
		found := under(strings.Join(args[:words+1], " "))
		if len(found) == 0 {
			break
		}
		words, next = words+1, found
	}
	if words == 0 {
		name, _, _ := strings.Cut(args[0], "=")
		if _, known := flagOf(commandSpec{}, name); known && slices.ContainsFunc(args, isCommandWord) {
			return nil, usageError("the flag %q comes before the command; give flags after it", args[0])
		}
		return nil, usage(args)
	}
	said, rest := strings.Join(args[:words], " "), args[words:]
	switch {
	case len(rest) == 1 && rest[0] == "--"+flagHelp:
		return &invocation{command: commandSpec{name: said}, flags: map[string]string{flagHelp: ""}}, nil
	case len(rest) == 0 || len(rest) == 1 && rest[0] == "--"+flagJSON:
		return nil, usageError("%q needs a command after it: %s", said, strings.Join(next, ", "))
	case strings.HasPrefix(rest[0], "-") && flagBeforeEnd(rest, next):
		return nil, usageError("the flag %q comes before the end of the command; give flags after it", rest[0])
	}
	return nil, usageError("unknown command %q", said+" "+rest[0])
}

// flagBeforeEnd reports a flag, the first of rest, that stands where one of the
// next words of a command belongs.
func flagBeforeEnd(rest, next []string) bool {
	name, _, _ := strings.Cut(rest[0], "=")
	_, known := flagOf(commandSpec{}, name)
	return known || slices.ContainsFunc(rest[1:], func(a string) bool { return slices.Contains(next, a) })
}

// flagOf returns the flag of the command that is written as the name.
func flagOf(c commandSpec, name string) (flag, bool) {
	all := slices.Concat(globalFlags, c.flags)
	i := slices.IndexFunc(all, func(f flag) bool { return name == "--"+f.name || f.short != "" && name == "-"+f.short })
	if i < 0 {
		return flag{}, false
	}
	return all[i], true
}

// check refuses what the flags and arguments cannot mean together.
func (in *invocation) check() error {
	if in.has(flagHelp) {
		return nil
	}
	if by, given := in.flags[flagBy]; given && by != "user" && by != "agent" {
		return usageError("--by is %q; give user or agent", by)
	}
	switch {
	case len(in.args) < in.command.least && in.command.name == commandPlanInit:
		return usageError("%s needs a path", in.command.name)
	case len(in.args) < in.command.least && changesTodos(in.command.name):
		return usageError("%s needs an ID", in.command.name)
	case len(in.args) < in.command.least && strings.HasSuffix(in.command.args, "<step>"):
		return usageError("%s needs a step", in.command.name)
	case len(in.args) < in.command.least && strings.HasPrefix(in.command.name, "workspace "):
		return usageError("%s needs %s", in.command.name, in.command.args)
	case len(in.args) < in.command.least:
		return usageError("%s needs a plan", in.command.name)
	case in.command.most != anyNumber && len(in.args) > in.command.most:
		return usageError("unexpected argument %q", in.args[in.command.most])
	// It would be read as the working directory.
	case (in.command.name == commandCheck || in.command.name == commandPlanInit) && slices.Contains(in.args, ""):
		return usageError("a path is empty; give it a value or leave it out")
	}
	for _, filter := range []string{flagGroup, flagPriority} {
		if in.has(filter) && len(in.args) > 0 {
			return usageError("--%s filters the overview, and a plan is named", filter)
		}
	}
	if level, given := in.flags[flagPriority]; given {
		upper := strings.ToUpper(level)
		if !slices.Contains([]string{"P0", "P1", "P2", "P3"}, upper) {
			return usageError("%q is not a priority; give P0, P1, P2 or P3", level)
		}
		in.flags[flagPriority] = upper
	}
	return nil
}

// help lists the commands and their flags, or one command and its flags. The
// first word of commands of two words lists them.
func help(only string) string {
	asked := func(c commandSpec) bool {
		return only == "" || only == c.name || strings.HasPrefix(c.name, only+" ")
	}
	var b strings.Builder
	prefix := "usage: "
	for _, c := range commands {
		if asked(c) {
			fmt.Fprintf(&b, "%sratchet %s %s\n         %s\n", prefix, c.name, c.args, c.summary)
			prefix = "       "
		}
	}
	if only == "" {
		b.WriteString("       ratchet --version\n       ratchet --help\n")
	}
	write := func(title string, flags []flag) {
		flags = slices.DeleteFunc(slices.Clone(flags), func(f flag) bool { return f.hidden })
		if len(flags) == 0 {
			return
		}
		b.WriteString("\n" + title + ":\n")
		for _, f := range flags {
			name := "--" + f.name
			if f.short != "" {
				name = "-" + f.short + ", " + name
			}
			fmt.Fprintf(&b, "  %-26s %s\n", strings.TrimSpace(name+" "+f.value), f.help)
		}
	}
	for _, c := range commands {
		if asked(c) {
			write("flags of "+c.name, c.flags)
		}
	}
	write("flags of every command, after the command word", globalFlags)
	return b.String()
}

func changesTodos(command string) bool { return verbs[command] != "" }

// misplacedFlag is said of a hidden flag where it does not belong, without its
// name.
const misplacedFlag = "a flag comes before the command, or is not one of the command's"

func isHiddenFlag(word string) bool {
	name, _, _ := strings.Cut(word, "=")
	return name == "--"+flagOutOfOrder
}
