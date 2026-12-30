package plan

type Event string

const (
	// EventStart records the start of a step.
	EventStart Event = "start"
	EventClose Event = "close"
)
