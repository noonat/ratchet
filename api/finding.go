package api

// FindingCode names the kind of a finding of ratchet check (AGC-22). Like a
// refusal's code, it is never renamed or reused. Findings can concern one
// plan, its relationships to other plans, or workspace files and settings.
type FindingCode string

const (
	// FindingCodeUnknownMark is a checkbox with a mark that Ratchet does not
	// know.
	FindingCodeUnknownMark FindingCode = "unknown-mark"
	// FindingCodeCheckboxInDecisions is a checkbox in the Decisions section.
	FindingCodeCheckboxInDecisions FindingCode = "checkbox-in-decisions"
	// FindingCodeDecisionsRepeated is a second Decisions section.
	FindingCodeDecisionsRepeated FindingCode = "decisions-repeated"
	// FindingCodeBlockOutsideStep is a step block in a section that is no step.
	FindingCodeBlockOutsideStep FindingCode = "block-outside-step"
	// FindingCodeUnreadablePlan is a plan that cannot be read.
	FindingCodeUnreadablePlan FindingCode = "unreadable-plan"
	// FindingCodeBadRow is a record row that cannot be read.
	FindingCodeBadRow FindingCode = "bad-row"
	// FindingCodeUnreadableBlock is a step block that cannot be read.
	FindingCodeUnreadableBlock FindingCode = "unreadable-block"
	// FindingCodeAfterLandingOrder is a step that is not after-landing below one
	// that is.
	FindingCodeAfterLandingOrder FindingCode = "after-landing-order"
	// FindingCodeSkipMissing is a skipped todo with no skip row.
	FindingCodeSkipMissing FindingCode = "skip-missing"
	// FindingCodeOpenInClosedStep is an open or in-progress todo in a closed
	// step.
	FindingCodeOpenInClosedStep FindingCode = "open-in-closed-step"
	// FindingCodeCloseUnbacked is a close or checked row that the rows before
	// it do not back.
	FindingCodeCloseUnbacked FindingCode = "close-unbacked"
)

// FindingCodeTitleMissing is advice that a listing gives and the check command
// does not report (FMT-3).
const FindingCodeTitleMissing FindingCode = "title-missing"

const (
	// FindingCodeDuplicatePlanID is two files with one plan ID.
	FindingCodeDuplicatePlanID FindingCode = "duplicate-plan-id"
	// FindingCodeDependencyUnknown is a depends_on entry that names no plan.
	FindingCodeDependencyUnknown FindingCode = "dependency-unknown"
	// FindingCodeDependencySelf is a plan in its own depends_on.
	FindingCodeDependencySelf FindingCode = "dependency-self"
	// FindingCodeDependencyRepeated is a depends_on entry listed twice.
	FindingCodeDependencyRepeated FindingCode = "dependency-repeated"
	// FindingCodeDependencyCycle is a cycle of dependencies.
	FindingCodeDependencyCycle FindingCode = "dependency-cycle"
	// FindingCodeGroupNearMatch is the group of a single plan that is close to
	// the name of another group.
	FindingCodeGroupNearMatch FindingCode = "group-near-match"
)

const (
	// FindingCodeOpenInDoneFolder is an open plan in a folder for finished work.
	FindingCodeOpenInDoneFolder FindingCode = "open-in-done-folder"
	// FindingCodeBadSettings is a settings file with an unknown key, a wrong
	// type, a bad mapping or a newer version.
	FindingCodeBadSettings FindingCode = "bad-settings"
	// FindingCodeRepositoryMisplaced is a "repository" object in a file that is
	// not at a mapped repository's root.
	FindingCodeRepositoryMisplaced FindingCode = "repository-misplaced"
	// FindingCodeLogsNotIgnored is a "logs" folder inside a repository that git
	// does not ignore.
	FindingCodeLogsNotIgnored FindingCode = "logs-not-ignored"
	// FindingCodeApprovalLoosened is a workspace "approval" of none under a
	// user's default of eyeball.
	FindingCodeApprovalLoosened FindingCode = "approval-loosened"
)
