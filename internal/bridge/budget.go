// Byte budgets for the backpressure matrix (upstream bridge.rs's
// semaphores): a budget is held from the moment data enters the
// server's memory until the receiving socket took it. Over budget the
// taker waits — the client's TCP socket backs up, which is the
// backpressure.
package bridge

import (
	"time"
)

// budget is a counting semaphore over bytes. Permits are whole bytes;
// acquisitions are all-or-nothing.
type budget struct {
	sem chan struct{}
}

func newBudget(capacity int) *budget {
	return &budget{sem: make(chan struct{}, capacity)}
}

// available reports the free capacity.
func (b *budget) available() int {
	return cap(b.sem) - len(b.sem)
}

// tryAcquire takes n bytes at once, or nothing.
func (b *budget) tryAcquire(n int) bool {
	if n > b.available() {
		return false
	}
	for i := 0; i < n; i++ {
		select {
		case b.sem <- struct{}{}:
		default:
			// Someone else took some while we were filling: give
			// back what we took.
			for j := 0; j < i; j++ {
				<-b.sem
			}
			return false
		}
	}
	return true
}

// acquire waits for n bytes until done is closed (the session ended),
// polling like upstream's tokio semaphore await would be woken by
// releases. Only used on the rare stall path.
func (b *budget) acquire(n int, done <-chan struct{}) bool {
	for {
		if b.tryAcquire(n) {
			return true
		}
		select {
		case <-done:
			return false
		case <-time.After(500 * time.Microsecond):
		}
	}
}

// release gives n bytes back.
func (b *budget) release(n int) {
	for i := 0; i < n; i++ {
		select {
		case <-b.sem:
		default:
			return
		}
	}
}
