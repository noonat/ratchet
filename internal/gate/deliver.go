package gate

import (
	"context"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

const (
	// defaultBacklogBytes is how many bytes of lines wait for a slow reader before
	// lines are left out of what it gets.
	defaultBacklogBytes = 8 * 1024 * 1024
	// defaultPatienceDuration is how long Run waits for a reader that takes nothing,
	// after a cancel or a timeout.
	defaultPatienceDuration time.Duration = 2 * time.Second
	// lineOverheadBytes is what a line costs in memory beyond its text: its event,
	// its Line and the growth of the queue. Without it, empty lines would be
	// held without a limit.
	lineOverheadBytes = 128
)

// cost is what a line of that text counts against the output backlog.
func cost(text string) int {
	return lineOverheadBytes + len(text)
}

// delivery calls the caller's functions, from one goroutine of its own. A
// command never waits for them: a reader that stalls would otherwise block the
// command's pipe, and with it the commands of other directories and the log.
type delivery struct {
	output           func(Line)
	done             func(int, Result)
	backlogBytes     int
	patienceDuration time.Duration

	mu    sync.Mutex
	queue []event
	// size is the cost of the lines that are queued or being delivered.
	size int
	// left counts the lines left out since the last one that was queued, and
	// lost those of each command that were not delivered.
	left int
	// behind is set once a line has been left out.
	behind bool
	lost   []int
	// inFlight is the line whose delivery has not returned.
	inFlight *Line
	// closed says that nothing more will be queued, and abandoned that lines
	// are no longer delivered, so one that arrives is only counted.
	closed    bool
	abandoned bool
	panicked  string

	// wake tells the goroutine that the queue changed, returned says that a
	// call of a function has returned, and finished that the goroutine has.
	wake     chan struct{}
	returned chan struct{}
	finished chan struct{}
}

// event is a line or a result to deliver. The result is behind a pointer, so
// that a line's event is small.
type event struct {
	line   *Line
	index  int
	result *Result
}

// newDelivery starts the goroutine. onPanic is called when a function of the
// caller panics, so that the gate's commands can be stopped.
func newDelivery(g Gate, onPanic func()) *delivery {
	d := &delivery{
		output: g.Output, done: g.Done, backlogBytes: g.BacklogBytes, patienceDuration: g.PatienceDuration,
		lost: make([]int, len(g.Commands)),
		wake: make(chan struct{}, 1), returned: make(chan struct{}, 1), finished: make(chan struct{}),
	}
	if d.backlogBytes == 0 {
		d.backlogBytes = defaultBacklogBytes
	}
	if d.patienceDuration == 0 {
		d.patienceDuration = defaultPatienceDuration
	}
	go d.deliver(onPanic)
	return d
}

func poke(to chan<- struct{}) {
	select {
	case to <- struct{}{}:
	default:
	}
}

func (d *delivery) deliver(onPanic func()) {
	defer close(d.finished)
	defer func() {
		if v := recover(); v != nil {
			d.mu.Lock()
			d.panicked = fmt.Sprintf("delivering a gate's output: %v\n\n%s", v, debug.Stack())
			d.abandoned = true
			d.mu.Unlock()
			onPanic()
		}
	}()
	for {
		d.mu.Lock()
		switch {
		case d.closed && len(d.queue) == 0:
			d.mu.Unlock()
			return
		case len(d.queue) == 0:
			d.mu.Unlock()
			<-d.wake
			continue
		}
		next := d.queue[0]
		d.queue = shift(d.queue)
		d.inFlight = next.line
		d.mu.Unlock()

		switch {
		case next.line == nil && d.done != nil:
			d.done(next.index, *next.result)
		case next.line != nil && d.output != nil:
			d.output(*next.line)
		}

		d.mu.Lock()
		if next.line != nil {
			d.size -= cost(next.line.Text)
		}
		d.inFlight = nil
		d.mu.Unlock()
		poke(d.returned)
	}
}

// line queues a line. When too much is waiting already, a command's line is left
// out and counted.
func (d *delivery) line(l Line) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.abandoned:
		d.count(&l)
		return
	case l.Command > 0 && d.size > 0 && d.size+cost(l.Text) > d.backlogBytes:
		d.count(&l)
		d.left++
		d.behind = true
		return
	}
	d.sayWhatWasLeftOut()
	d.queue = append(d.queue, event{line: &l})
	d.size += cost(l.Text)
	poke(d.wake)
}

// leftAny reports that lines have been left out.
func (d *delivery) leftAny() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.behind
}

// count records a line that is not delivered. The caller holds the lock.
func (d *delivery) count(l *Line) {
	if l.Command > 0 {
		d.lost[l.Command-1]++
	}
}

// sayWhatWasLeftOut queues the narration of a gap, where the gap is. The caller
// holds the lock.
func (d *delivery) sayWhatWasLeftOut() {
	if d.left == 0 {
		return
	}
	text := fmt.Sprintf("%d lines were not delivered, because the reader of this output was behind", d.left)
	d.queue = append(d.queue, event{line: &Line{Stream: StreamRatchet, Text: text}})
	d.size += cost(text)
	d.left = 0
}

// result queues a command's result. It is never left out.
func (d *delivery) result(index int, r Result) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Lines of this command that were left out are noted before it is reported.
	d.sayWhatWasLeftOut()
	d.queue = append(d.queue, event{index: index, result: &r})
	poke(d.wake)
}

// finish waits until everything queued has been delivered. After a cancel, or
// when urgent is set, it gives up on a call that has not returned for as long as
// its patience interval, and after a cancel it waits no longer than that in all. It
// returns the number of lines of each command that were not delivered.
func (d *delivery) finish(ctx context.Context, urgent bool) []int {
	d.mu.Lock()
	d.sayWhatWasLeftOut()
	d.closed = true
	d.mu.Unlock()
	poke(d.wake)

	var idle, limit <-chan time.Time
	canceled := ctx.Done()
	if urgent {
		idle = time.After(d.patienceDuration)
	}
	for waiting := true; waiting; {
		select {
		case <-d.finished:
			waiting = false
		case <-d.returned:
			if idle != nil {
				idle = time.After(d.patienceDuration)
			}
		case <-canceled:
			canceled, limit = nil, time.After(d.patienceDuration)
		case <-idle:
			waiting = false
		case <-limit:
			waiting = false
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.abandoned = true
	if d.inFlight != nil {
		d.count(d.inFlight)
	}
	for _, e := range d.queue {
		if e.line != nil {
			d.count(e.line)
		}
	}
	d.queue = nil
	poke(d.wake)
	return slices.Clone(d.lost)
}

// failure is the message of a panic in a function of the caller, or empty.
func (d *delivery) failure() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.panicked
}
