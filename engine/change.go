package engine

import (
	"bytes"
	"context"
	"os"
	"slices"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// change writes one plan. Every command that changes a plan calls it, so that
// none changes one that another file has the ID of (ID-2). r holds the scope,
// and is nil without one. With create, a file that is not there is created.
//
// The change can be called more than once, and only the last call's result is
// written (CON-1). Every error is a Refusal, but for a cancel. One after the
// file was changed is an UnflushedError too.
func (e Engine) change(ctx context.Context, r *reading, file string, create bool, change files.ChangeFunc) error {
	if refusal := r.duplicate(file); refusal != nil {
		return refusal
	}
	return e.write(ctx, r, file, create, change)
}

// write is change for plan append, which looks for two files with one ID under
// the lock and says itself what they are refused as (STA-9).
func (e Engine) write(ctx context.Context, r *reading, file string, create bool, change files.ChangeFunc) error {
	change = r.samePlan(file, change)
	write := e.writer.Write
	if create {
		write = e.writer.Create
	}
	err := write(ctx, file, change)
	var refusal *api.Refusal
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refusal):
		return refusal
	// A cancel is the caller's own, and not a file that could not be written.
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return err
	}
	failed := &api.Refusal{
		Code:    api.CodeIO,
		Message: err.Error(),
		Path:    file,
	}
	var unflushed *UnflushedError
	if errors.As(err, &unflushed) {
		return &changedRefusal{
			refusal: failed,
			cause:   err,
		}
	}
	return failed
}

// changedRefusal refuses a change that was made and whose folder could not be
// flushed. A caller takes either error from it: the Refusal to print, and the
// UnflushedError to tell that the file was changed.
type changedRefusal struct {
	refusal *api.Refusal
	cause   error
}

func (c *changedRefusal) Error() string { return c.refusal.Message }

// Unwrap returns the two errors.
func (c *changedRefusal) Unwrap() []error { return []error{c.refusal, c.cause} }

// samePlan keeps a change from a file that, once the lock is held, holds
// another plan than the one found at its path, as git can leave it. An edit
// does not know which plan it changes (CON-3). A change that writes nothing is
// let through, so that the command can say what is wrong with the file.
func (r *reading) samePlan(file string, change files.ChangeFunc) files.ChangeFunc {
	i := r.find(file)
	if i < 0 || r.entries[i].Plan.ScopeID() == "" {
		return change
	}
	found := r.entries[i].Plan.ScopeID()
	return func(before []byte) ([]byte, error) {
		after, err := change(before)
		if err != nil || bytes.Equal(before, after) {
			return after, err
		}
		if now := plan.Parse(before); now.IsPlan && now.ScopeID() != found {
			return nil, r.otherPlan(i, found)
		}
		return after, nil
	}
}

// otherPlan refuses a change of the file of the plan of the index, which holds
// another one than found, the plan that the command saw there.
func (r *reading) otherPlan(i int, found string) *api.Refusal {
	return &api.Refusal{
		Code: api.CodeIDChanged,
		Message: "the file no longer holds the plan " + found + ", which was at this path when the command " +
			"looked, so nothing was written",
		Fix:  []string{"ratchet list" + r.listing.Flags()},
		Path: r.listing.Name(r.listing.Plans[i]),
	}
}

// duplicate refuses a file that is a plan of the scope whose ID another of its
// plans has. A file from outside the scope is not one of the two.
func (r *reading) duplicate(file string) *api.Refusal {
	i := r.find(file)
	if i < 0 || !slices.ContainsFunc(r.entries[i].Findings, func(f plan.Finding) bool {
		return f.Code == api.FindingCodeDuplicatePlanID
	}) {
		return nil
	}
	return r.view(i).unreadable()
}

// name returns what output calls a plan file: the name that the listing has for
// it, and else its absolute path (DIS-3).
func (r *reading) name(file string) string {
	if i := r.find(file); i >= 0 {
		return r.listing.Name(r.listing.Plans[i])
	}
	return file
}

// find returns the index of the plan of the scope that is the file, by whatever
// path, and -1 when none is.
func (r *reading) find(file string) int {
	if r == nil {
		return -1
	}
	info, err := os.Stat(file)
	if err != nil {
		return -1
	}
	return slices.IndexFunc(r.listing.Plans, func(f *scope.Found) bool {
		other, err := os.Stat(f.File)
		return f.InScope && err == nil && os.SameFile(info, other)
	})
}
