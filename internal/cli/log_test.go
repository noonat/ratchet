package cli

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

func TestTheLog(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-11/6")

	body := front("1", "repos: [app]") + "# A\n\n" + steps("x")
	tree1 := "t1"
	trees := map[string]*string{"app": &tree1}
	zero, one := 0, 1
	gate := plan.Row{Event: plan.EventGate, Step: "Step 1", Run: "make", Repo: "app", Dir: ".", Before: trees, After: trees}
	failed, killed, passed := gate, gate, gate
	failed.Exit, killed.Ended, passed.Exit = &one, plan.EndedKilled, &zero
	content := recorded(t, body,
		ready(t, body),
		plan.Row{Event: plan.EventStart, Step: "Step 1", Trees: trees},
		failed,
		killed,
		passed,
		plan.Row{Event: plan.EventAck, By: plan.RoleUser, Via: "boss", Step: "Step 1", Ack: "reviewed", Channel: plan.ChannelTool},
		plan.Row{Event: plan.EventBlock, By: plan.RoleAgent, Step: "Step 1", Reason: "two\nlines"},
		plan.Row{Event: plan.EventUnblock, By: plan.RoleUser, Step: "Step 1", Note: "solved"},
		plan.Row{Event: plan.EventReopen, By: plan.RoleUser, Step: "s-abcdef", Title: "Old step", Reason: "again"},
		plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "later"},
	)
	root := tree(t, map[string]string{"a.md": content})
	row := func(minute, rest string) string { return "2026-03-01T10:" + minute + ":00Z  " + rest + "\n" }
	prints(t, root,
		row("00", "ready  by user")+
			row("01", "start  by ratchet  Step 1")+
			row("02", "gate  by ratchet  Step 1  make in app, . exited 1")+
			row("03", "gate  by ratchet  Step 1  make in app, . killed")+
			row("04", "gate  by ratchet  Step 1  make in app, . exited 0")+
			row("05", "ack  by user via boss  Step 1  reviewed (tool)")+
			row("06", `block  by agent  Step 1  two\nlines`)+
			row("07", "unblock  by user  Step 1  solved")+
			row("08", "reopen  by user  Old step  again")+
			row("09", "park  by user  later"),
		"log", "a", "--dir", ".")

	// The JSON holds each row as the record does, null included.
	got := holds(t, root, []string{
		`{"n":2,"step_title":"Step 1","at":"2026-03-01T10:01:00Z","event":"start","by":"ratchet","step":"` +
			stepID(t, body, "Step 1") + `","title":"Step 1","trees":{"app":"t1"}}`,
		`"exit":null,"ended":"killed","ms":0`,
		`{"n":10,"at":"2026-03-01T10:09:00Z","event":"park","by":"user","reason":"later"}`,
	}, "log", "a", "--dir", ".", "--json")
	if strings.Count(got, `"n":`) != 10 {
		t.Errorf("got:\n%s", got)
	}
}

func TestThePlanThatCannotBeShown(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{"a.md": front("1") + "# A\n\n" + steps(" ") + "## Record\n\n```ratchet-record\nnot a row\n```\n"})
	path := "a.md:15: "
	for _, verb := range []string{"list", "log"} {
		fails(t, root, 1, []string{"ratchet: " + path, "fix: ratchet check a.md --dir .\n"}, verb, "a", "--dir", ".")
		got := command(root, verb, "a", "--dir", ".", "--json")
		if got.code != 1 || !strings.HasPrefix(got.stdout, `{"error":{"code":"unreadable-plan",`) {
			t.Errorf("%s: exit %d: %s", verb, got.code, got.stdout)
		}
	}
}
