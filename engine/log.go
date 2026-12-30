package engine

import (
	"encoding/json"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/scope"
)

// Log is every row of a plan's record (STA-11).
type Log struct {
	// Log is the plan record in file order.
	api.Log
	// Notices are warnings to display on standard error.
	Notices []string
}

// Log returns the rows of the plan in the order of the file.
func (e Engine) Log(q scope.Request, name string) (*Log, error) {
	r, err := e.open(q)
	if err != nil {
		return nil, err
	}
	v, err := r.named(name)
	if err != nil {
		return nil, err
	}
	titles := map[string]string{}
	for _, step := range v.entry.Report.Steps {
		titles[step.ID] = step.Title
	}
	result := &Log{Log: api.Log{Rows: []api.Row{}, Workspace: r.workspace()}}
	for i, row := range v.entry.Plan.Rows {
		// api.Row has the record's field names, so a row holds what its line
		// does.
		line, err := row.Encode()
		if err != nil {
			return nil, err
		}
		one := api.Row{}
		if err := json.Unmarshal([]byte(line), &one); err != nil {
			return nil, errors.Wrap(err, "reading a row of the record")
		}
		one.N = i + 1
		if row.Step != "" {
			one.StepTitle = row.Title
			if title, found := titles[row.Step]; found {
				one.StepTitle = title
			}
		}
		result.Rows = append(result.Rows, one)
	}
	result.Notices = r.warnings
	return result, nil
}
