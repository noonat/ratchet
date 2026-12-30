package files

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

// lockInterval is the time between two tries of a lock. Every waiter wakes at
// each one, so with a shorter interval many waiters take the CPU from the writer
// that holds the lock. An interval that grows to 10ms leaves the lock idle
// between writers. It does not make the wait fair, because flock keeps no queue.
const lockInterval = 5 * time.Millisecond

// lock takes an exclusive flock on f, and tries until the deadline or until ctx
// is canceled. A flock that blocks cannot be canceled, so each try is
// non-blocking. busy is called after each try that found the lock held. start is
// when the write began, which the error counts from, and after is time.After.
func lock(
	ctx context.Context, f *os.File, start, deadline time.Time, after func(time.Duration) <-chan time.Time, busy func(),
) error {
	for {
		if err := ctx.Err(); err != nil {
			return errors.Wrap(err, "waiting for the lock")
		}
		locked, err := tryLock(f)
		if err != nil {
			return errors.Wrap(err, "locking")
		}
		if locked {
			return nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			return errors.New(fmt.Sprintf("the lock could not be taken after waiting %v", time.Since(start).Round(time.Millisecond)))
		}
		busy()
		select {
		case <-ctx.Done():
		case <-after(min(lockInterval, left)):
		}
	}
}
