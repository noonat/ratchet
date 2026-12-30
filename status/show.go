package status

// Word is the one word a text view shows for a plan (STA-6).
type Word int

const (
	// WordParked is shown when the plan is parked.
	WordParked Word = iota + 1
	// WordFinished is shown when the plan's work is finished.
	WordFinished
	// WordWorking is shown when work has started and remains open.
	WordWorking
	// WordReady is shown for an approved plan before work starts.
	WordReady
	// WordDraft is shown for a plan that is neither working nor ready.
	WordDraft
)

var wordNames = [...]string{WordParked: "parked", WordFinished: "finished", WordWorking: "working", WordReady: "ready", WordDraft: "draft"}

func (w Word) String() string { return wordNames[w] }

// FlagKind is what a text view adds to the word for a plan that needs a user's
// attention (STA-6). The flags are declared in display order.
type FlagKind int

const (
	// FlagKindNeverApproved marks work on a draft plan.
	FlagKindNeverApproved FlagKind = iota + 1
	// FlagKindChangedSinceApproval marks a contract change after approval.
	FlagKindChangedSinceApproval
	// FlagKindEditedSinceApproval marks a text edit after approval that preserved the contract.
	FlagKindEditedSinceApproval
	// FlagKindWaitingOn is followed by each dependency of Entry.Waiting.
	FlagKindWaitingOn
	// FlagKindReadyToLand marks a working plan whose steps before landing are closed.
	FlagKindReadyToLand
	// FlagKindBlockedSteps marks a plan with blocked steps.
	FlagKindBlockedSteps
	// FlagKindStartedAhead marks steps started ahead of a prerequisite that remains unmet.
	FlagKindStartedAhead
	// FlagKindDetachedGroups marks record rows grouped under IDs of missing steps.
	FlagKindDetachedGroups
	// FlagKindRunInProgress marks a plan held by a run.
	FlagKindRunInProgress
)

var flagNames = [...]string{
	FlagKindNeverApproved:        "never approved",
	FlagKindChangedSinceApproval: "changed since approval",
	FlagKindEditedSinceApproval:  "edited since approval",
	FlagKindWaitingOn:            "waiting on",
	FlagKindReadyToLand:          "ready to land",
	FlagKindBlockedSteps:         "blocked",
	FlagKindStartedAhead:         "started ahead",
	FlagKindDetachedGroups:       "detached",
	FlagKindRunInProgress:        "run in progress",
}

func (k FlagKind) String() string { return flagNames[k] }

// Flag is one flag of a plan.
type Flag struct {
	// Kind identifies the condition shown by the flag.
	Kind FlagKind
	// Count is that of the blocked steps, the steps started ahead or the
	// detached groups.
	Count int
}

// Show returns the word and the flags of a plan's status, which text views
// show and no JSON carries (STA-13). running reports a run that holds the plan.
// A plan with an error has neither.
func (e *Entry) Show(running bool) (Word, []Flag) {
	if e.Err != nil {
		return 0, nil
	}
	var word Word
	switch {
	case e.Work == WorkParked:
		word = WordParked
	case e.Work == WorkFinished:
		word = WordFinished
	case e.Work == WorkStarted:
		word = WordWorking
	case e.Approval == ApprovalReady || e.Approval == ApprovalEditedSinceReady:
		word = WordReady
	default:
		word = WordDraft
	}

	var flags []Flag
	add := func(when bool, kind FlagKind) {
		if when {
			flags = append(flags, Flag{Kind: kind})
		}
	}
	count := func(n int, kind FlagKind) {
		if n > 0 {
			flags = append(flags, Flag{Kind: kind, Count: n})
		}
	}
	blocked, ahead := 0, 0
	for _, step := range e.Report.Steps {
		if step.Blocked != nil {
			blocked++
		}
		if len(step.Ahead) > 0 {
			ahead++
		}
	}
	working := word == WordWorking
	add(working && e.Approval == ApprovalDraft, FlagKindNeverApproved)
	add(e.Approval == ApprovalChangedSinceReady, FlagKindChangedSinceApproval)
	add(e.Approval == ApprovalEditedSinceReady, FlagKindEditedSinceApproval)
	add(len(e.Waiting()) > 0, FlagKindWaitingOn)
	// STA-6 asks for an after-landing step too. A working plan that is ready to
	// land has one, since with none of them it would be finished.
	add(working && e.ReadyToLand, FlagKindReadyToLand)
	count(blocked, FlagKindBlockedSteps)
	count(ahead, FlagKindStartedAhead)
	count(len(e.Report.Detached), FlagKindDetachedGroups)
	add(running, FlagKindRunInProgress)
	return word, flags
}
