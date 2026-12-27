// Package good has enumerations named as they should be, and constants that
// are no enumeration.
package good

import "time"

type state int

type Kind string

const (
	stateReady state = iota
	stateDone
	// An untyped constant in the same list is no constant of state.
	limit = 5
)

const (
	KindHeading Kind = "heading"
	kindText    Kind = "text"
)

type level int

const (
	levelLow  level = 1
	levelHigh       = levelLow + 1
	atLeast         = levelHigh > levelLow
)

// Constants of a basic type, of another package's type and of an alias are no
// enumeration.
const (
	first  = "a"
	second = "b"
)

const (
	one int = iota
	two
)

const (
	poll time.Duration = 1
	wait time.Duration = 2
)

type text = string

const (
	hello text = "hello"
	bye   text = "bye"
)

// A type with one constant has no enumeration.
type code string

const usage code = "usage"
