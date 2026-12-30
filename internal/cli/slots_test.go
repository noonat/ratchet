package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
)

func TestGateRefusesAnInvalidSlotLimit(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/4")
	g := newHooked(t, "echo started")
	before := content(t, g.plan)
	for _, value := range []string{"two", "-1", "", "1.5"} {
		got := session(g.root, []string{"RATCHET_GATE_SLOTS=" + value}, nil, "gate", g.step, "--json")
		err := refusalOf(t, got, api.CodeBadSettings)
		if !strings.Contains(err.Message, "RATCHET_GATE_SLOTS") || !strings.Contains(err.Message, `"`+value+`"`) {
			t.Errorf("limit %q: %s", value, err.Message)
		}
		if strings.Contains(got.stderr, "started") || content(t, g.plan) != before {
			t.Errorf("the gate with limit %q ran a command", value)
		}
	}
}

func TestGateNeedsAStateFolderOnlyWithASlotLimit(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "GATE-10/6")
	g := newHooked(t, `echo "${RATCHET_GATE_SLOT-unset}"`)
	before := content(t, g.plan)
	for _, dir := range []string{"", g.root + "/hook"} {
		got := session(g.root, []string{"XDG_STATE_HOME=" + dir, "RATCHET_GATE_SLOTS=2"}, nil,
			"gate", g.step, "--json")
		err := refusalOf(t, got, api.CodeIO)
		if !strings.Contains(err.Path, "ratchet/slots") ||
			!strings.Contains(err.Message, "Set XDG_STATE_HOME to a writable folder") {
			t.Errorf("state folder %q: %+v", dir, *err)
		}
		if strings.Contains(got.stderr, "1|") || content(t, g.plan) != before {
			t.Errorf("the gate ran with no usable state folder %q", dir)
		}
	}
	got := session(g.root, []string{"PATH=" + os.Getenv("PATH")}, nil, "gate", g.step)
	succeeded(t, got)
	if !strings.Contains(got.stderr, "1| unset\n") {
		t.Errorf("the unlimited command got a slot:\n%s", got.stderr)
	}
}

func TestAGateUsesTheWorkspaceSlotFolder(t *testing.T) {
	t.Parallel()
	g := newHooked(t, `echo "${RATCHET_GATE_SLOT-unset}"`)
	home := t.TempDir()
	got := session(g.root, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "RATCHET_GATE_SLOTS=2"}, nil,
		"gate", g.step)
	succeeded(t, got)
	if !strings.Contains(got.stderr, "1| 1\n") {
		t.Errorf("gate output has no slot number:\n%s", got.stderr)
	}
	slot := filepath.Join(home, ".local", "state", "ratchet", "slots", "1")
	if got := content(t, slot); got != "" {
		t.Errorf("released slot contains %q", got)
	}
}
