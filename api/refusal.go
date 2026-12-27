// Package api holds the types of Ratchet's JSON output (AGC-13), which the
// command line and callers of the engine share (ENG-2).
package api

// Code names the kind of a refusal (AGC-10). A code is never renamed or reused.
type Code string

// CodeUsage is a command-line mistake.
const CodeUsage Code = "usage"

// Refusal says why Ratchet did not do what was asked, and how to fix it. It is
// an error, and a caller branches on Code, never on Message.
type Refusal struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	// Fix holds complete commands, to run in order.
	Fix []string `json:"fix,omitempty"`
	// Items are what Message names.
	Items []Item `json:"items,omitempty"`
	Path  string `json:"path,omitempty"`
	Line  int    `json:"line,omitempty"`
	// Change is the text for the user to commit (DIS-7).
	Change string `json:"change,omitempty"`
}

// Item is one thing a refusal names, such as a match of an ambiguous name or an
// open todo.
type Item struct {
	ID    string `json:"id,omitempty"`
	Title string `json:"title,omitempty"`
	Path  string `json:"path,omitempty"`
	// Count is nil when the item has no count, because 0 is a count.
	Count *int `json:"count,omitempty"`
}

// Error returns the message alone. The command line prints the rest.
func (r *Refusal) Error() string {
	return r.Message
}

// ErrorDocument is what a command prints with --json when a refusal stops it.
type ErrorDocument struct {
	Error *Refusal `json:"error"`
}
