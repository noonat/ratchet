package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

func TestTheChannelOfAnAck(t *testing.T) {
	t.Parallel()

	const rule = `{"permissions": {"ask": ["Bash(ratchet plan append ack:*)"]}}`
	tests := []struct {
		name string
		by   plan.Role
		via  string
		// environment is added to HOME, a folder of the test's, which HOME/ in a
		// value stands for.
		environment []string
		// settings are files by their path from that folder or the plan's, which is the working one.
		settings map[string]string
		want     plan.Channel
	}{
		{
			name: "a user",
			by:   plan.RoleUser,
			want: plan.ChannelCLI,
		},
		{
			name:        "a user in a session with the rule",
			by:          plan.RoleUser,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"home/.claude/settings.json": rule,
			},
			want: plan.ChannelCLI,
		},
		{
			name: "a tool",
			by:   plan.RoleUser,
			via:  "boss",
			want: plan.ChannelTool,
		},
		{
			name:        "an agent's tool",
			by:          plan.RoleAgent,
			via:         "boss",
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"home/.claude/settings.json": rule,
			},
			want: plan.ChannelTool,
		},
		{
			name:        "an agent in another harness",
			by:          plan.RoleAgent,
			environment: []string{"RATCHET_BY=agent"},
			settings: map[string]string{
				"home/.claude/settings.json": rule,
			},
			want: plan.ChannelRelay,
		},
		{
			name:        "Claude Code with no settings",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			want:        plan.ChannelRelay,
		},
		{
			name:        "the user's settings",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"home/.claude/settings.json": rule,
			},
			want: plan.ChannelPrompt,
		},
		{
			name:        "the folder named for the user's settings",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=", "CLAUDE_CONFIG_DIR=HOME/config"},
			settings: map[string]string{
				"home/config/settings.json": rule,
			},
			want: plan.ChannelPrompt,
		},
		{
			name:        "the home folder's when another is named",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1", "CLAUDE_CONFIG_DIR=HOME/config"},
			settings: map[string]string{
				"home/.claude/settings.json": rule,
			},
			want: plan.ChannelRelay,
		},
		{
			name:        "the project's settings",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"project/.claude/settings.json": rule,
			},
			want: plan.ChannelPrompt,
		},
		{
			name:        "the project's local settings",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"project/.claude/settings.local.json": rule,
			},
			want: plan.ChannelPrompt,
		},
		{
			name:        "the settings of a folder above",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"home/work/.claude/settings.json": rule,
			},
			want: plan.ChannelPrompt,
		},
		{
			name:        "a rule that allows it",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"home/.claude/settings.json": strings.Replace(rule, `"ask"`, `"allow"`, 1),
			},
			want: plan.ChannelRelay,
		},
		{
			name:        "settings that are not JSON",
			by:          plan.RoleAgent,
			environment: []string{"CLAUDECODE=1"},
			settings: map[string]string{
				"home/.claude/settings.json": rule + "}",
			},
			want: plan.ChannelRelay,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// A step with no gate command needs no repository, so the test is of
			// the channel alone.
			home := t.TempDir()
			// The working folder is in the home folder, as most are.
			q := scope.Request{Dir: filepath.Join(home, "work", "project")}
			q.Plan = filepath.Join(q.Dir, "a.md")
			if err := os.MkdirAll(q.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			content := text("9", "", "# Acked\n\n## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] Do\n")
			if err := os.WriteFile(q.Plan, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			read := func() *plan.Plan {
				content, err := os.ReadFile(q.Plan)
				if err != nil {
					t.Fatal(err)
				}
				return plan.Parse(content)
			}
			step := read().Steps()[0].ID
			for path, content := range tt.settings {
				from, rest, _ := strings.Cut(path, "/")
				base := home
				if from == "project" {
					base = q.Dir
				}
				full := filepath.Join(base, rest)
				if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			variables := []string{"HOME=" + home}
			for _, v := range tt.environment {
				variables = append(variables, strings.Replace(v, "=HOME/", "="+home+"/", 1))
			}
			for _, acks := range [][]string{nil, {"reviewed"}} {
				report, err := engine.Engine{}.CloseStep(t.Context(), q, engine.StepClose{
					Step: step,
					Acks: acks,
					Caller: engine.Caller{
						By:  tt.by,
						Via: tt.via,
					},
					Env: variables,
				})
				if err != nil || !report.Document.Results[0].OK {
					t.Fatal(err, report)
				}
			}
			var found []plan.Row
			for _, row := range read().Rows {
				if row.Event == plan.EventAck {
					found = append(found, row)
				}
			}
			if len(found) != 1 || found[0].Channel != tt.want || found[0].By != tt.by || found[0].Via != tt.via {
				t.Errorf("rows %+v, want %s", found, tt.want)
			}
		})
	}
}
