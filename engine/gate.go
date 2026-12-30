package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/scope"
	"github.com/noonat/ratchet/status"
)

const (
	// proofsFolder is the folder of proof files beside a plan (GATE-12).
	proofsFolder = "proofs"
	// defaultCancelLimit is how long CheckGate still waits for git after a
	// cancel. It is a judgment: a fingerprint of 10,000 files was measured at
	// 215 ms at most (GATE-8).
	defaultCancelLimit = 10 * time.Second
)

// GateRequest is one run of a step's gate.
type GateRequest struct {
	// Plan is the parsed plan of the file, and Step one of its steps.
	Plan *plan.Plan
	Step plan.Section
	// File is the plan's absolute path, which is left out of the fingerprint of
	// a repository that holds it (GATE-8).
	File string
	// Workspace says where the repositories are. It may be nil.
	Workspace *scope.Workspace
	// Via is the tool that the caller says it is, written in each row (STA-1).
	Via string
	// Reuse takes a recorded pass that still holds in place of a run (GATE-7).
	// ratchet gate leaves it false (GATE-6).
	Reuse bool
	// Starter runs the commands. Log, Output and Done are those of gate.Gate.
	// Env selects the machine's gate slots. A missing RATCHET_GATE_SLOTS
	// entry uses the default limit (GATE-10).
	Env     []string
	Starter gate.Starter
	Log     *gate.Log
	Output  func(GateLine)
	Done    func(int, gate.Result)
}

// RepositoryChange is a repository that changed while the gate ran.
type RepositoryChange struct {
	Repo string
	// Paths are those that differ, and empty when they cannot be told.
	Paths []string
	// Unfingerprinted says why one of the two fingerprints could not be taken,
	// and is empty when both were and they differ.
	Unfingerprinted string
}

// GateCheck is how a step's gate went. Nothing of it is written: the caller
// appends Rows to the record, also when the gate did not pass.
type GateCheck struct {
	// Passed says that every command passed or reused a pass, on the files of
	// Trees.
	Passed   bool
	Canceled bool
	// Runs has one entry for each command, in the gate's order.
	Runs []api.GateRun
	// Rows are the gate rows of the commands that ran to an end.
	Rows []plan.Row
	// Relied names the pass of each command, and is nil unless Passed. Still
	// says whether it holds under rows that were read later.
	Relied []plan.Relied
	// Trees holds the fingerprint of each repository of the gate, and nil for one
	// that could not be taken. It is taken after the last command when one ran
	// to its end, and before any when every pass was reused. The whole map is nil
	// when commands were to run and none ran to its end. A close records these,
	// and takes no other fingerprint.
	Trees map[string]*string
	// Changed are the repositories whose files changed while the commands ran,
	// which fails every command that exited 0 (GATE-2).
	Changed []RepositoryChange
	// Unfingerprinted says why a repository has no fingerprint, of those that
	// were taken last.
	Unfingerprinted map[string]string

	commands []status.Command
}

// Still returns the entries of Relied as the rows now have them, and false when
// the gate did not pass or a reused pass no longer holds, as after another
// process recorded a failure of its command. A close calls it on the rows that
// it reads under the plan's lock, before it appends Rows. A later pass can stand
// in place of the one that was reused, and Relied and Runs then name it.
//
// The commands that ran are not looked at, and their passes close this step,
// which the rows above the close back (STA-14). A failure that another process
// recorded while they ran ends their reuse by a later gate, which GATE-7's rule
// on times sees to.
func (c *GateCheck) Still(rows []plan.Row) ([]plan.Relied, bool) {
	if !c.Passed {
		return nil, false
	}
	relied := slices.Clone(c.Relied)
	for i := range relied {
		if !relied[i].Reused {
			continue
		}
		row, ok := status.Reusable(rows, c.commands[i], c.Trees)
		if !ok {
			return nil, false
		}
		relied[i] = reliedPass(c.commands[i], row.Step, row.At, true)
	}
	c.Relied = relied
	for i := range relied {
		if relied[i].Reused {
			c.Runs[i].At = relied[i].At.UTC().Format(time.RFC3339)
		}
	}
	return slices.Clone(relied), true
}

func reliedPass(c status.Command, step string, at time.Time, reused bool) plan.Relied {
	return plan.Relied{Run: c.Run, Repo: c.Repo, Dir: c.Dir, Step: step, At: at, Reused: reused}
}

// gateRepository is a repository that a command of a gate runs in.
type gateRepository struct {
	name    string
	root    string
	timeout time.Duration
}

// CheckGate runs a step's gate, or as much of it as has no pass that still
// holds. It does not look at the step's todos or acks.
//
// Each repository is fingerprinted once before the first command and once after
// the last, and every command that runs shares both. A change after the second
// one is a change after the gate, which the fingerprints in the record show.
// When no command runs to its end, the first fingerprint is the only one. After
// a cancel, git gets the engine's CancelLimit, and a fingerprint that it has not
// taken by then is null. A command that exited 0 then has no row, unless another
// repository is seen to have changed.
//
// An error means that the gate is unknown or the call was canceled before any
// command started, and nothing ran.
func (e Engine) CheckGate(ctx context.Context, q GateRequest) (*GateCheck, error) {
	// This refuses a plan with a row that cannot be read. Such a row is not among
	// Plan.Rows, and it can be the failure that ends a pass.
	commands, err := status.Gate(q.Plan, q.Step)
	if err != nil {
		return nil, err
	}
	resolved, err := gate.Resolve(q.Workspace, commands)
	if err != nil {
		return nil, err
	}
	var repos []gateRepository
	for _, c := range resolved {
		if slices.ContainsFunc(repos, func(r gateRepository) bool { return r.name == c.Repo }) {
			continue
		}
		root, err := q.Workspace.GateDir(c.Repo, ".")
		if err != nil {
			return nil, err
		}
		repos = append(repos, gateRepository{name: c.Repo, root: root, timeout: c.RepoTimeout})
	}

	check := &GateCheck{Unfingerprinted: map[string]string{}, commands: commands}
	var fingerprinter git.Git
	noGit := "there is no git to take it with"
	if len(repos) > 0 && e.Git != nil {
		if fingerprinter, err = e.Git(); err != nil {
			fingerprinter, noGit = nil, err.Error()
		}
	}
	fingerprint := func(ctx context.Context, r gateRepository) (string, error) {
		if fingerprinter == nil {
			return "", errors.New(noGit)
		}
		return fingerprinter.Fingerprint(ctx, r.root, git.FingerprintOptions{Plan: q.File, Timeout: r.timeout})
	}

	before := map[string]*string{}
	for _, r := range repos {
		tree, err := fingerprint(ctx, r)
		switch {
		// A canceled fingerprint says nothing about the files, so it is not
		// taken for one that cannot be taken.
		case ctx.Err() != nil:
			return nil, errors.Wrap(ctx.Err(), "taking the fingerprint of "+r.root)
		case err != nil:
			before[r.name], check.Unfingerprinted[r.name] = nil, err.Error()
		default:
			before[r.name] = &tree
		}
	}
	// The reasons of the first fingerprints, which the second ones replace.
	unfingerprinted := maps.Clone(check.Unfingerprinted)
	passes := make([]plan.Row, len(commands))
	if q.Reuse {
		for i, c := range commands {
			// A fingerprint holds no empty folder, so the folder of a command can
			// be gone while the files are the same. The command then runs, and
			// says so (DIS-6).
			if info, err := os.Stat(resolved[i].Folder); err != nil || !info.IsDir() {
				continue
			}
			if row, ok := status.Reusable(q.Plan.Rows, c, before); ok {
				passes[i], resolved[i].Reused = row, row.At
			}
		}
	}
	if q.Reuse && q.Output != nil {
		// A close says how many commands it will run, after every check
		// that could refuse it has passed (AGC-15).
		running := 0
		for _, c := range resolved {
			if c.Reused.IsZero() {
				running++
			}
		}
		if running > 0 {
			word := "commands"
			if running == 1 {
				word = "command"
			}
			q.Output(GateLine{Stream: gate.StreamRatchet, Text: fmt.Sprintf("running %d %s", running, word)})
		}
	}
	slot := gate.SlotScope{Env: q.Env, Directory: filepath.Dir(q.File)}
	if q.Workspace != nil {
		slot.Directory = q.Workspace.Dir
		if q.Workspace.File != nil && q.Workspace.File.Workspace != nil {
			slot.Workspace = q.Workspace.File.Workspace.Name
		}
	}
	results, err := gate.RunWithSlots(ctx, gate.Gate{
		Commands: resolved, Proofs: filepath.Join(filepath.Dir(q.File), proofsFolder),
		Starter: q.Starter, Log: q.Log, Output: q.Output, Done: q.Done,
	}, slot)
	if err != nil {
		return nil, err
	}
	check.Runs = gate.Runs(results)

	// The commands that ended before a cancel have rows (STA-2), which need the
	// fingerprints after them, so git is not stopped by the cancel at once.
	limited, stop := withGrace(ctx, cmp.Or(e.CancelLimit, defaultCancelLimit))
	defer stop()
	after := before
	// cut are the repositories whose second fingerprint git did not take in the
	// time that a cancel left it. Nothing is known of what changed in them.
	var cut []string
	switch {
	case slices.ContainsFunc(results, ranToAnEnd):
		after = fingerprintsAfter(limited, repos, fingerprint, check.Unfingerprinted)
		check.Trees = after
		if limited.Err() != nil {
			for repo, tree := range after {
				if tree == nil && before[repo] != nil {
					cut = append(cut, repo)
				}
			}
		}
	case !slices.ContainsFunc(results, func(r gate.Result) bool { return r.Outcome != gate.OutcomeReused }):
		check.Trees = after
	default:
		check.Trees = nil
	}
	for _, repo := range status.Differing(after, before) {
		if slices.Contains(cut, repo) {
			continue
		}
		change := RepositoryChange{Repo: repo, Unfingerprinted: cmp.Or(check.Unfingerprinted[repo], unfingerprinted[repo])}
		if before[repo] != nil && after[repo] != nil {
			change.Unfingerprinted = ""
		}
		if from, to := before[repo], after[repo]; from != nil && to != nil {
			i := slices.IndexFunc(repos, func(r gateRepository) bool { return r.name == repo })
			// The paths only help the reader, so a failure to list them leaves
			// the change as it is.
			changes, err := fingerprinter.ChangedPaths(limited, repos[i].root, *from, *to)
			if err == nil {
				for _, c := range changes {
					change.Paths = append(change.Paths, c.Path)
				}
			}
		}
		check.Changed = append(check.Changed, change)
	}

	// This is read after git was asked for the last time, which a cancel does not
	// stop at once.
	// A Starter can also report a cancel that ctx does not show.
	check.Canceled = ctx.Err() != nil || slices.ContainsFunc(results, func(r gate.Result) bool {
		return r.Outcome == gate.OutcomeCanceled
	})
	check.Passed = !check.Canceled && len(check.Changed) == 0
	for i, r := range results {
		if r.Outcome == gate.OutcomeReused {
			check.Relied = append(check.Relied, reliedPass(commands[i], passes[i].Step, passes[i].At, true))
			continue
		}
		if !ranToAnEnd(r) {
			check.Passed = false
			continue
		}
		// Whether a command that exited 0 passed cannot be told without the
		// fingerprints after it. A row would hold a null one, which makes it a
		// failure and ends the acks already given (STA-4), so it is left as a
		// canceled command is. A change that was seen fails it all the same.
		if r.Outcome == gate.OutcomePassed && len(cut) > 0 && len(check.Changed) == 0 {
			check.Runs[i].Outcome, check.Passed = api.OutcomeCanceled, false
			continue
		}
		row := gateRow(q, r, before, after)
		check.Rows = append(check.Rows, row)
		check.Relied = append(check.Relied, reliedPass(commands[i], row.Step, row.At, false))
		switch {
		case r.Outcome != gate.OutcomePassed:
			check.Passed = false
		case len(check.Changed) > 0:
			check.Runs[i].Outcome = api.OutcomeFailed
		}
	}
	if !check.Passed {
		check.Relied = nil
	}
	return check, nil
}

// withGrace returns a context that ends only when ctx has been done for limit,
// or when the function it returns is called.
func withGrace(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	graced, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-time.After(limit):
			cancel()
		case <-graced.Done():
		}
	})
	return graced, func() {
		stop()
		cancel()
	}
}

// fingerprintsAfter takes the fingerprints of the repositories side by side, so
// that one which is slow does not use up the time of the others. It puts the
// reason of each that it cannot take in why, and removes that of each it can.
func fingerprintsAfter(
	ctx context.Context, repos []gateRepository,
	fingerprint func(context.Context, gateRepository) (string, error), why map[string]string,
) map[string]*string {
	trees, failures := make([]*string, len(repos)), make([]error, len(repos))
	var taken sync.WaitGroup
	for i, r := range repos {
		taken.Go(func() {
			tree, err := fingerprint(ctx, r)
			if err != nil {
				failures[i] = err
				return
			}
			trees[i] = &tree
		})
	}
	taken.Wait()
	after := map[string]*string{}
	for i, r := range repos {
		after[r.name] = trees[i]
		delete(why, r.name)
		if failures[i] != nil {
			why[r.name] = failures[i].Error()
		}
	}
	return after
}

// ranToAnEnd reports a command that was run and has a result to record. A
// canceled one has none (STA-2).
func ranToAnEnd(r gate.Result) bool {
	return r.Outcome == gate.OutcomePassed || r.Outcome == gate.OutcomeFailed || r.Outcome == gate.OutcomeTimedOut
}

// gateRow is the row of a command that ran to an end (STA-2).
func gateRow(q GateRequest, r gate.Result, before, after map[string]*string) plan.Row {
	row := plan.Row{
		At: r.Finished.UTC().Truncate(time.Second), Event: plan.EventGate, By: plan.RoleRatchet, Via: q.Via,
		Step: q.Step.ID, Title: q.Step.Title,
		Run: r.Command.Run, Repo: r.Command.Repo, Dir: r.Command.Dir,
		Millis: r.Finished.Sub(r.Started).Milliseconds(), Before: before, After: after,
	}
	switch r.End {
	case proc.EndExited:
		row.Exit = &r.Code
	case proc.EndTimedOut:
		row.Ended = plan.EndedTimedOut
	case proc.EndSignaled:
		row.Ended = plan.EndedKilled
	case proc.EndCanceled:
		// gate.Run gives such a command the outcome canceled, which has no row.
		fallthrough
	default:
		row.Ended = plan.EndedNotStarted
	}
	return row
}
