package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/plan"
)

// acked returns a workspace whose step needs two acks, and was said to be done.
func acked(t *testing.T, hook string) hooked {
	t.Helper()
	g := newHooked(t, hook)
	text := content(t, g.plan)
	text = strings.Replace(text, "## Stream\n\n", "## Stream\n\n```ratchet\nacks: [reviewed, shipped]\n```\n\n", 1)
	if err := os.WriteFile(g.plan, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"start", "done"} {
		if got := gateCommand(g.root, command, g.step); got.code != 0 {
			t.Fatal(got.stderr)
		}
	}
	return g
}

// ack runs the ack verb with --json on the step, and returns its result.
func (g hooked) ack(t *testing.T, args ...string) (ran, api.Result) {
	t.Helper()
	got := gateCommand(g.root, slices.Concat([]string{"plan", "append", "ack", g.step, "--json"}, args)...)
	var document api.Results
	decode(t, got.stdout, &document)
	if len(document.Results) != 1 {
		t.Fatalf("%+v\n%s", document, got.stderr)
	}
	return got, document.Results[0]
}

func TestThePlanAppendAckCommand(t *testing.T) {
	t.Parallel()

	g := acked(t, "true")
	got := gateCommand(g.root, "plan", "append", "ack", g.step, "reviewed")
	if got.code != 0 || !strings.Contains(got.stdout, g.step+"  acked  (waiting-for-acks)") ||
		!strings.Contains(got.stdout, "note: waiting for these acks from a user: shipped") {
		t.Fatalf("%d %q\n%s", got.code, got.stdout, got.stderr)
	}
	again := gateCommand(g.root, "plan", "append", "ack", g.step, "reviewed")
	if again.code != 0 || !strings.Contains(again.stdout, "already acked, nothing changed") {
		t.Errorf("%d %q\n%s", again.code, again.stdout, again.stderr)
	}
	ran, result := g.ack(t, "shipped")
	if ran.code != 0 || !result.OK || result.After.Status != "closed" || result.Close == nil ||
		!slices.Equal(result.Close.Acks.Given, []string{"reviewed", "shipped"}) {
		t.Fatalf("%d %+v %+v\n%s", ran.code, result, result.Close, ran.stderr)
	}
	closed := gateCommand(g.root, "plan", "append", "ack", g.step, "shipped")
	if closed.code != 0 || !strings.Contains(closed.stdout, "already acked, nothing changed") {
		t.Errorf("%d %q\n%s", closed.code, closed.stdout, closed.stderr)
	}
	for _, args := range [][]string{{g.step}, {}} {
		usage := gateCommand(g.root, slices.Concat([]string{"plan", "append", "ack"}, args)...)
		if usage.code != 2 {
			t.Errorf("%q: %d %s", args, usage.code, usage.stderr)
		}
	}
}

// Nothing that a caller leaves out records an agent's ack as a user's (STA-3).
func TestWhoAnAckIsRecordedAs(t *testing.T) {
	t.Parallel()

	_, terminal := openTerminal(t)
	tests := []struct {
		name string
		// atTerminal is set for standard input that is a terminal.
		atTerminal  bool
		environment []string
		args        []string
		by          plan.Role
		channel     plan.Channel
	}{
		{
			name:    "a pipe",
			by:      plan.RoleAgent,
			channel: plan.ChannelRelay,
		},
		{
			name:       "a terminal",
			atTerminal: true,
			by:         plan.RoleUser,
			channel:    plan.ChannelCLI,
		},
		{
			name:        "Claude Code at a terminal",
			atTerminal:  true,
			environment: []string{"CLAUDECODE=1"},
			by:          plan.RoleAgent,
			channel:     plan.ChannelRelay,
		},
		{
			name:        "RATCHET_BY that says user",
			atTerminal:  true,
			environment: []string{"RATCHET_BY=user"},
			by:          plan.RoleAgent,
			channel:     plan.ChannelRelay,
		},
		{
			name:    "--via alone",
			args:    []string{"--via", "boss"},
			by:      plan.RoleAgent,
			channel: plan.ChannelTool,
		},
		{
			name:       "--by agent at a terminal",
			atTerminal: true,
			args:       []string{"--by", "agent"},
			by:         plan.RoleAgent,
			channel:    plan.ChannelRelay,
		},
		{
			name:        "--by user in Claude Code",
			environment: []string{"CLAUDECODE=1"},
			args:        []string{"--by", "user"},
			by:          plan.RoleUser,
			channel:     plan.ChannelCLI,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := acked(t, "true")
			process := Process{
				Env:   append([]string{"RATCHET_GATE_SLOTS=0"}, tt.environment...),
				Stdin: strings.NewReader(""),
			}
			if tt.atTerminal {
				process.Stdin = terminal
			}
			args := slices.Concat([]string{"plan", "append", "ack", g.step, "reviewed"}, tt.args)
			if got := with(process, g.root, args...); got.code != 0 {
				t.Fatal(got.stderr)
			}
			found := rows(t, g.plan, plan.EventAck)
			if len(found) != 1 || found[0].By != tt.by || found[0].Channel != tt.channel {
				t.Errorf("rows %+v", found)
			}
		})
	}
}

// A command printed to a caller who said who it is says it again, since without
// it an agent at a terminal would be recorded as a user (STA-3, AGC-7).
func TestAPrintedFixKeepsWhoTheCallerIs(t *testing.T) {
	t.Parallel()

	g := acked(t, "test ! -e broken")
	if err := os.WriteFile(filepath.Join(g.root, "app", "broken"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, result := g.ack(t, "reviewed", "shipped", "--by", "agent", "--via", "a tool")
	if got.code != 1 || result.Error == nil || result.Error.Code != api.CodeGateFailed || result.Close == nil {
		t.Fatalf("%d %+v %+v\n%s", got.code, result, result.Error, got.stderr)
	}
	want := "ratchet done " + g.step + " --by agent --via 'a tool'"
	if !slices.Equal(result.Error.Fix, []string{want}) {
		t.Errorf("fix %q, want %q", result.Error.Fix, want)
	}
	if len(rows(t, g.plan, plan.EventAck)) != 0 {
		t.Errorf("%s", content(t, g.plan))
	}
	early, result := g.ack(t, "reviewed", "--by=agent")
	if early.code != 1 || result.Error == nil || result.Error.Code != api.CodeAckTooEarly ||
		!slices.Equal(result.Error.Fix, []string{"ratchet done " + g.step + " --by agent"}) {
		t.Errorf("%d %+v", early.code, result.Error)
	}
}
