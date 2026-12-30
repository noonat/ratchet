package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noonat/ratchet/plan"
)

// askAckRule is the permission rule of Claude Code that makes it ask a user
// before an agent runs the ack verb (AGC-18).
const askAckRule = "Bash(ratchet plan append ack:*)"

// The names under which Claude Code keeps its settings.
const (
	claudeFolder        = ".claude"
	claudeSettings      = "settings.json"
	claudeLocalSettings = "settings.local.json"
)

// ackChannel returns how an ack was given, as far as Ratchet can tell
// (STA-3). dir is the working directory, and env the caller's environment.
func ackChannel(c Caller, env []string, dir string) plan.Channel {
	switch {
	case c.Via != "":
		return plan.ChannelTool
	case c.By == plan.RoleUser:
		return plan.ChannelCLI
	}
	if _, set := variable(env, "CLAUDECODE"); set && asksForAcks(env, dir) {
		return plan.ChannelPrompt
	}
	return plan.ChannelRelay
}

// variable returns the value of a variable in the environment.
func variable(env []string, name string) (value string, set bool) {
	for _, v := range env {
		if found, rest, ok := strings.Cut(v, "="); ok && found == name {
			value, set = rest, true
		}
	}
	return value, set
}

// asksForAcks reports the ask rule for the ack verb in a settings file that
// Claude Code reads for the working directory: the user's, or one of a
// .claude folder there or above. A file that cannot be read holds no rule.
func asksForAcks(env []string, dir string) bool {
	home, _ := variable(env, "HOME")
	var files []string
	user, set := variable(env, "CLAUDE_CONFIG_DIR")
	if !set && home != "" {
		user = filepath.Join(home, claudeFolder)
	}
	if user != "" {
		files = append(files, filepath.Join(user, claudeSettings))
	}
	// The engine does not ask the process for its working directory (ENG-2), so
	// a caller that gives no full path has no folders that are read.
	if !filepath.IsAbs(dir) {
		return slices.ContainsFunc(files, holdsAskRule)
	}
	dir = filepath.Clean(dir)
	for {
		// The home folder's is the user's, which is listed already, or is not
		// read when another folder is named for it.
		if dir != home {
			files = append(
				files,
				filepath.Join(dir, claudeFolder, claudeSettings),
				filepath.Join(dir, claudeFolder, claudeLocalSettings),
			)
		}
		if above := filepath.Dir(dir); above != dir {
			dir = above
			continue
		}
		return slices.ContainsFunc(files, holdsAskRule)
	}
}

func holdsAskRule(path string) bool {
	// Reading a pipe or a device would not end.
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var settings struct {
		Permissions struct {
			Ask []string `json:"ask"`
		} `json:"permissions"`
	}
	return json.Unmarshal(content, &settings) == nil && slices.Contains(settings.Permissions.Ask, askAckRule)
}
