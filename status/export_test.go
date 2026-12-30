package status

// These test-only names let the external status_test package check the
// canonical JSON directly. Comparing the JSON shows where a form differs
// when a hash changes.
var (
	Canonical = canonical
	Forms     = forms
)

// Steps gives external tests access to the report for an individual plan.
var Steps = stepReport
