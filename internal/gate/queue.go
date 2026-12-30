package gate

// shift returns the queue without its first element, which it clears. The array
// below the queue is kept until an append outgrows it, so a dropped element that
// stayed in it would hold its memory, and a limit on the queue would not limit
// that.
func shift[T any](queue []T) []T {
	clear(queue[:1])
	return queue[1:]
}
