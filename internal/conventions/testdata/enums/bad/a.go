package bad

type state int

type Kind string

const (
	stateReady state = iota
	idle
	stateless
	_
)

const (
	Markdown Kind = "markdown"
	textKind      = Kind("text")
	Kindlike      = (Kind)("like")
)

type mask uint

const (
	maskFirst mask = 1 << iota
	second
	third = second | maskFirst
)
