package race

import "testing"

func TestRace(t *testing.T) {
	t.Parallel()
	n := 0
	done := make(chan struct{})
	go func() {
		n++
		close(done)
	}()
	n++
	<-done
	t.Log(n)
}
