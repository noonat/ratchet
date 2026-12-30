package cli

import (
	"context"
	"strings"

	urfave "github.com/urfave/cli/v3"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// closesStep reports the arguments of a done that is a step's: one ID, and it
// is a step's. A step among other IDs is refused with the todos (AGC-2).
func closesStep(args []string) bool {
	ids := engine.SplitIDs(args)
	return len(ids) == 1 && engine.IsStepID(ids[0])
}

// closeView closes the step named, or gives it the acks, and prints each line of
// its gate's output as it arrives.
func closeView(
	ctx context.Context, p Process, e engine.Engine, q scope.Request, step string, acks []string,
	parsed *urfave.Command,
) (view, error) {
	ctx, stop := duringGate(ctx, p)
	defer stop()
	report, err := e.CloseStep(ctx, q, engine.StepClose{
		Step: step, Acks: acks, Caller: caller(p, parsed.String(flagBy), parsed.String(flagVia)), Env: p.Env,
		Output: func(line engine.GateLine) { writeGateLine(p, line) },
	})
	if err != nil {
		return view{}, err
	}
	text := closePage(report, len(acks) > 0)
	if !parsed.Bool(flagJSON) {
		_, id, qualified := strings.Cut(step, ":")
		if !qualified {
			id = step
		}
		h := hintContext{step: id}
		r := report.Document.Results[0]
		h.closed = r.Close != nil && r.Close.Status == "closed" && !report.Unchanged
		if h.closed {
			defaults, _ := scope.UserDefaults(q.Env)
			var object *scope.WorkspaceObject
			if workspace, _ := scope.Find(q); workspace != nil {
				object = workspace.File.Workspace
			}
			h.agentCommits = scope.CommitsFor(object, defaults) == scope.CommitsAgent
		}
		var flags []string
		for _, name := range []string{flagBy, flagVia} {
			if value := parsed.String(name); value != "" {
				flags = append(flags, " --"+name+" "+scope.Quote(value))
			}
		}
		h.flags = strings.Join(flags, "")
		addChangeHints(&text, e, q, report.Document.Results, h)
	}
	return view{
		document: report.Document, text: text, warnings: report.Notices,
		failures: report.Failures,
		failed:   !report.Document.Results[0].OK,
	}, nil
}

// closePage is a line for each command of the gate, then the todos finished and
// the step's status. An ack that asked for no close has the line of a row that
// was appended. A refusal is printed after it, on standard error.
func closePage(report *engine.CloseReport, ack bool) page {
	var p page
	r := report.Document.Results[0]
	if r.Close != nil {
		addGateRuns(&p, r.Close.Gates)
		for _, run := range r.Close.Gates {
			// The runs of a gate share one log.
			if run.Log != "" {
				p.add("", plain("log: "+run.Log))
				break
			}
		}
	}
	if r.OK {
		if ack && r.Close == nil {
			return appendedPage(r, plan.EventAck, report.Unchanged)
		}
		return append(p, resultPage(r, report.Unchanged)...)
	}
	for _, note := range r.Notes {
		p.add("  ", cell{text: "note: " + note, style: styleYellow})
	}
	return p
}
