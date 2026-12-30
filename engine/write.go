package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
)

// UnflushedError is returned by a write that changed the file and then could
// not flush its folder.
type UnflushedError = files.UnflushedError

// Write replaces the content of the file at path, which must be absolute, with
// what change returns for it, as Ratchet writes its own files: under the lock of
// the folder, with one rename (CON-1). A program built on Ratchet writes its
// files with it (ENG-2).
//
// Every error but an UnflushedError means that nothing was written, and a
// missing file is an error that matches fs.ErrNotExist. change gets a copy of
// the content. It can be called more than once, its result must not be empty
// unless the file is, and it must not write a file of the same folder, which
// would wait for its own lock.
func (e Engine) Write(ctx context.Context, path string, change func(content []byte) ([]byte, error)) error {
	return e.writer.Write(ctx, path, change)
}

// Create is Write for a file that may not exist, whose change then gets nil.
func (e Engine) Create(ctx context.Context, path string, change func(content []byte) ([]byte, error)) error {
	return e.writer.Create(ctx, path, change)
}

var priorityLevels = []plan.Priority{plan.PriorityP0, plan.PriorityP1, plan.PriorityP2, plan.PriorityP3}

// SetPriority sets the priority of the plan that the name is for, or with ""
// removes it (ORD-17). It asks nothing of the plan's status, and works on one
// that a run holds. Its error is a Refusal, but for a cancel, and one after the
// file was changed is an UnflushedError too.
func (e Engine) SetPriority(ctx context.Context, q scope.Request, name string, level plan.Priority) error {
	if level != "" && !slices.Contains(priorityLevels, level) {
		return &api.Refusal{Code: api.CodeUsage, Message: fmt.Sprintf("%q is not a priority", level)}
	}
	r, err := e.open(q)
	if err != nil {
		return err
	}
	found, err := r.listing.Plan(name)
	if err != nil {
		return err
	}

	err = e.change(ctx, r, found.File, false, plan.SetPriority(level).Apply)
	var refusal *api.Refusal
	if errors.As(err, &refusal) {
		refusal.Path = found.Path
		if refusal.Code == api.CodeUnreadablePlan {
			refusal.Fix = view{
				listing: r.listing,
				found:   found,
			}.check()
		}
	}
	return err
}
