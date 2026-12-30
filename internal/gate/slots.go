package gate

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/scope"
)

const (
	slotsVariable   = "RATCHET_GATE_SLOTS"
	slotVariable    = "RATCHET_GATE_SLOT"
	defaultSlotPoll = 100 * time.Millisecond
)

// SlotScope describes the holder and supplies the gate's environment (GATE-10).
type SlotScope struct {
	// Env supplies the slot count, inherited slot, and state directory settings.
	Env []string
	// Directory is the directory to display for this holder.
	Directory string
	// Workspace is the workspace name to display for this holder.
	Workspace string
	// Poll is how often a waiting gate looks for a free slot. Zero uses
	// the default (ENG-11).
	Poll time.Duration
}

type slot struct {
	file   *os.File
	number int
}

type holder struct {
	PID       int       `json:"pid"`
	Started   time.Time `json:"started"`
	Directory string    `json:"directory"`
	Workspace string    `json:"workspace"`
}

func (s *slot) release() {
	if s.file != nil {
		_ = s.file.Truncate(0)
		files.ReleaseRunLock(s.file)
		s.file = nil
	}
}

// slotLimit reads the limit and the nested mark from the environment. A
// missing RATCHET_GATE_SLOTS uses the default of 2 (GATE-10).
func slotLimit(env []string) (uint64, bool, error) {
	value, nested := "2", false
	for _, entry := range env {
		key, v, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		switch key {
		case slotsVariable:
			value = v
		case slotVariable:
			nested = true
		}
	}
	limit, err := strconv.ParseUint(value, 10, strconv.IntSize-1)
	if err != nil {
		return 0, false, &api.Refusal{
			Code:    api.CodeBadSettings,
			Message: fmt.Sprintf("%s=%q must be zero or a positive integer", slotsVariable, value),
		}
	}
	return limit, nested, nil
}

// takeSlot takes one slot for the entire gate, or leaves a nested, unlimited
// or non-running gate without a new slot. The limit is checked even when no
// slot will be taken, so an invalid value fails the gate (GATE-10). Lock
// files are kept on release so that a waiter cannot take a lock on an inode
// no longer reached by other gates.
func takeSlot(ctx context.Context, q SlotScope, record recorder, want bool) (slot, error) {
	limit, nested, err := slotLimit(q.Env)
	if err != nil {
		return slot{}, err
	}
	if nested || limit == 0 || !want {
		return slot{}, nil
	}
	state := scope.StateDir(q.Env)
	if state == "" {
		return slot{}, slotError(
			"$XDG_STATE_HOME/ratchet/slots or $HOME/.local/state/ratchet/slots",
			errors.New("neither XDG_STATE_HOME nor HOME gives an absolute directory"),
		)
	}
	dir := filepath.Join(state, "slots")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return slot{}, slotError(dir, err)
	}

	var previous []holder
	poll := q.Poll
	if poll <= 0 {
		poll = defaultSlotPoll
	}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return slot{}, errors.Wrap(err, "waiting for a gate slot")
		}
		s, occupied, err := scanSlots(dir, int(limit), q)
		switch {
		case err != nil:
			return slot{}, slotError(dir, err)
		case s.file != nil:
			if previous != nil {
				record.narrate("acquired gate slot %d", s.number)
			}
			return s, nil
		case !slices.Equal(previous, occupied):
			record.narrate(
				"waiting for a gate slot, %d of %d in use: %s",
				len(occupied),
				limit,
				describeHolders(occupied),
			)
			previous = occupied
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func slotError(dir string, err error) *api.Refusal {
	return &api.Refusal{
		Code: api.CodeIO, Path: dir,
		Message: fmt.Sprintf("cannot use the gate slots: %s. Set XDG_STATE_HOME to a writable folder", err),
	}
}

func scanSlots(dir string, limit int, q SlotScope) (slot, []holder, error) {
	var occupied []holder
	for i := range limit {
		number := i + 1
		f, locked, err := files.TrySlotLock(filepath.Join(dir, strconv.Itoa(number)))
		if err != nil {
			return slot{}, nil, err
		}
		if locked {
			s := slot{file: f, number: number}
			h := holder{PID: os.Getpid(), Started: time.Now().UTC(), Directory: q.Directory, Workspace: q.Workspace}
			if err := writeHolder(f, h); err != nil {
				s.release()
				return slot{}, nil, err
			}
			return s, occupied, nil
		}
		occupied = append(occupied, readHolder(f))
		_ = f.Close()
	}
	return slot{}, occupied, nil
}

func writeHolder(f *os.File, h holder) error {
	if err := f.Truncate(0); err != nil {
		return errors.Wrap(err, "clearing the gate slot")
	}
	return errors.Wrap(json.NewEncoder(f).Encode(h), "writing the gate slot holder")
}

func readHolder(f *os.File) holder {
	var h holder
	if err := json.NewDecoder(io.LimitReader(f, 64*1024)).Decode(&h); err != nil || h.PID <= 0 || h.Started.IsZero() {
		return holder{}
	}
	// The new holder can have acquired a lock before replacing metadata left
	// by a killed process. Its old PID must not appear in a waiting message.
	p, err := os.FindProcess(h.PID)
	if err != nil {
		return holder{}
	}
	defer func() { _ = p.Release() }()
	if err := p.Signal(syscall.Signal(0)); errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
		return holder{}
	}
	return h
}

func describeHolders(holders []holder) string {
	lines := make([]string, 0, len(holders))
	now := time.Now()
	for _, h := range holders {
		if h.PID == 0 {
			lines = append(lines, "a holder is starting")
			continue
		}
		lines = append(lines, fmt.Sprintf(
			"%q has held a slot for %s",
			cmp.Or(h.Workspace, h.Directory, "an unnamed workspace"),
			max(0, now.Sub(h.Started)).Truncate(time.Second),
		))
	}
	return strings.Join(lines, ", ")
}
