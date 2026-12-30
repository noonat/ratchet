package cli

import (
	"context"
	"fmt"
	"strconv"

	urfave "github.com/urfave/cli/v3"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/scope"
)

// gateView runs a step's gate (GATE-6). The gate's output goes to standard
// error as it arrives, so that standard output holds the result alone (AGC-13).
func gateView(
	ctx context.Context, p Process, e engine.Engine, q scope.Request, parsed *urfave.Command,
) (view, error) {
	ctx, stop := duringGate(ctx, p)
	defer stop()
	report, err := e.RunGate(ctx, q, engine.GateCommand{
		Step:   parsed.Args().First(),
		Caller: caller(p, parsed.String(flagBy), parsed.String(flagVia)),
		Env:    p.Env,
		Output: func(line engine.GateLine) { writeGateLine(p, line) },
	})
	if err != nil {
		return view{}, err
	}
	text := gatePage(report)
	if !parsed.Bool(flagJSON) && report.Plan != "" {
		addChangeHints(&text, e, q, []api.Result{{Plan: report.Plan, OK: true}}, hintContext{})
	}
	return view{
		document: report.Document, text: text, warnings: report.Notices, failures: report.Failures,
	}, nil
}

// writeGateLine writes one line of a gate as it arrives. A command's line is
// written after its number, so that no output reads as Ratchet's narration. The
// text is already safe for a terminal (AGC-12). A write that fails is dropped:
// the gate runs on, and its log, where it has one, has the line.
func writeGateLine(p Process, line engine.GateLine) {
	prefix := "ratchet: "
	if line.Command > 0 {
		prefix = strconv.Itoa(line.Command) + "| "
	}
	_, _ = fmt.Fprintf(p.Stderr, "%s%s\n", prefix, line.Text)
}

func gatePage(report *engine.GateReport) page {
	var page page
	runs := report.Document.Gates
	if len(runs) == 0 {
		page.add("", plain("the step"), plain(report.Title), plain("has no gate command, so nothing was run"))
		return page
	}
	addGateRuns(&page, runs)
	for _, run := range runs {
		// The runs of a gate share one log.
		if run.Log != "" {
			page.add("", plain("log: "+run.Log))
			break
		}
	}
	return page
}

// addGateRuns writes a line for each command of a gate that was run or whose
// pass was reused (GATE-9). The commands that run a gate call it with
// engine.GateCheck's Runs.
func addGateRuns(p *page, runs []api.GateRun) {
	for i := range runs {
		run := &runs[i]
		p.row("gates", "  ", plain(run.Command), plain("("+run.Repo+", "+run.Dir+")"), result(run))
	}
}
