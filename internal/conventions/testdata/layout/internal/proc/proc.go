package proc

import clock "time"

const (
	wait = 3 * clock.Second
	poll clock.Duration = clock.Millisecond
	pollDuration clock.Duration = clock.Millisecond
	canWait = clock.Second > 0
)

type command struct {
	timeout clock.Duration
	killAfterDuration clock.Duration
}
