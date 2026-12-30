package engine

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

// admit applies the refusals of GATE-5 to the step of the index in the view,
// in their order. add are the acks to record, which are the ones given that no
// row gives yet, and missing those still not given after them.
func (s *closer) admit(v view, i int) (add, missing []string, refusal *api.Refusal) {
	state := v.entry.Report.Steps[i]
	listed := scope.Quote(s.command.Step)
	if state.State == status.StateClosed {
		counted := closedWith(v.entry.Plan.Rows, s.step.ID)
		for _, name := range s.names {
			if !slices.Contains(counted, name) {
				return nil, nil, &api.Refusal{
					Code: api.CodeStepClosed,
					Message: listed + " was not acked, because the step " + strconv.Quote(s.step.Title) +
						" is closed, and its close did not count the ack " + strconv.Quote(name),
				}
			}
		}
		return nil, nil, nil
	}

	declared, err := state.Acks()
	if err != nil {
		var unread *api.Refusal
		if !errors.As(gateRefusal(v, err), &unread) {
			unread = &api.Refusal{Code: api.CodeUnreadableBlock, Message: err.Error()}
		}
		return nil, nil, unread
	}
	for _, name := range s.names {
		if !slices.ContainsFunc(declared, func(a status.Ack) bool { return a.Name == name }) {
			return nil, nil, s.undeclared(name, declared)
		}
	}
	if state.State != status.StateWaitingForAcks {
		return nil, nil, &api.Refusal{
			Code: api.CodeAckTooEarly,
			Message: listed + " was not acked, because the step " + strconv.Quote(s.step.Title) + " is " +
				state.State.String() + " and not waiting for acks, which it does once it is said to be done",
			Fix: []string{commandDonePrefix + s.command.Step + s.flags()},
		}
	}
	for _, a := range declared {
		if a.Given == nil && !slices.Contains(s.names, a.Name) {
			missing = append(missing, a.Name)
		}
	}
	for _, name := range s.names {
		if slices.ContainsFunc(declared, func(a status.Ack) bool { return a.Name == name && a.Given == nil }) {
			add = append(add, name)
		}
	}
	return add, missing, nil
}

// undeclared refuses a name that the step does not declare, listing those it
// does.
func (s *closer) undeclared(name string, declared []status.Ack) *api.Refusal {
	refusal := &api.Refusal{Code: api.CodeUndeclaredAck}
	needs := "it needs none"
	for i, a := range declared {
		if i == 0 {
			needs = "it declares " + a.Name
		} else {
			needs += ", " + a.Name
		}
		refusal.Items = append(refusal.Items, api.Item{Title: a.Name})
	}
	refusal.Message = scope.Quote(s.command.Step) + " was not acked, because the step " + strconv.Quote(s.step.Title) +
		" declares no ack " + strconv.Quote(name) + "; " + needs
	return refusal
}

// closedWith returns the acks that the step's latest close counted.
func closedWith(rows []plan.Row, step string) []string {
	for _, row := range slices.Backward(rows) {
		if row.Step == step && row.Event == plan.EventClose {
			return row.Acks
		}
	}
	return nil
}

// ackRows are the rows that record the acks.
func (s *closer) ackRows(names []string) []plan.Row {
	rows := make([]plan.Row, len(names))
	for i, name := range names {
		rows[i] = plan.Row{
			At:      s.engine.now().UTC().Truncate(time.Second),
			Event:   plan.EventAck,
			By:      s.command.Caller.By,
			Via:     s.command.Caller.Via,
			Step:    s.step.ID,
			Title:   s.step.Title,
			Ack:     name,
			Channel: s.channel,
		}
	}
	return rows
}

// give records acks that are not the last, which closes nothing and runs no
// gate. last is set, and nothing is written, when other acks have arrived since
// the command read the plan, so that these are the last and close the step.
func (s *closer) give(
	ctx context.Context, report *CloseReport, refused func(*api.Refusal) (*CloseReport, error),
) (last bool, err error) {
	var w written
	var runRefusal *api.Refusal
	e := s.withCloseGuard(api.CodeNotAllowed, &runRefusal)
	err = e.change(ctx, s.reading, s.file, false, func(content []byte) ([]byte, error) {
		w, last = written{}, false
		v, i, err := s.current(content)
		if err != nil {
			return nil, err
		}
		state := v.entry.Report.Steps[i]
		if w.refusal = cmp.Or(s.parked(v), runRefusal); w.refusal != nil {
			return content, nil
		}
		if state.State != status.StateClosed {
			if w.refusal = s.edited(v, v.entry.Plan.Steps()[i], state); w.refusal != nil {
				return content, nil
			}
		}
		add, missing, refusal := s.admit(v, i)
		w.status, w.missing, w.refusal = state.State, missing, refusal
		switch {
		case refusal != nil || len(add) == 0:
			return content, nil
		case len(missing) == 0:
			last = true
			return content, nil
		}
		w.recorded = true
		return plan.AppendRows(s.ackRows(add)...).Apply(content)
	})

	res := &report.Document.Results[0]
	switch {
	// The writer reads the context again before it writes.
	case errors.Is(err, context.Canceled):
		report.Failures = append(report.Failures, errors.New("the ack was canceled, so no ack is recorded"))
		return false, nil
	case err != nil:
		var refusal *api.Refusal
		if !errors.As(err, &refusal) {
			return false, err
		}
		_, err = refused(refusal)
		return false, err
	case w.refusal != nil:
		_, err = refused(w.refusal)
		return false, err
	case last:
		return true, nil
	}
	res.OK = true
	res.After = &api.ItemState{Status: w.status.String()}
	report.Unchanged = !w.recorded
	noteMissing(res, w.missing)
	return false, nil
}
