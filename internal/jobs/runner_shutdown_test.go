package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/service"
)

// WaitIdle must return once the Run context is cancelled. The server's
// restart path (cmd/server/main.go) depends on exactly this: cancel
// first, close the listeners, then WaitIdle — the runner's loop only
// exits when its context is cancelled, so calling WaitIdle without
// cancelling first deadlocks forever (the M9 wizard-restart hang).
// This test anchors the "cancel then WaitIdle returns" contract.
func TestWaitIdleReturnsAfterCancel(t *testing.T) {
	st := openTestStore(t)
	r := NewRunner(st, service.NewService(st, "api.example.test"), nil, 1, 1000, "api.example.test")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()

	cancel()
	idle := make(chan struct{})
	go func() {
		r.WaitIdle()
		close(idle)
	}()
	select {
	case <-idle:
	case <-time.After(10 * time.Second):
		t.Fatal("WaitIdle did not return after the Run context was cancelled")
	}
	// Run itself must have finished too (WaitIdle waits for the loop).
	select {
	case <-done:
	default:
		t.Fatal("Run has not returned after WaitIdle")
	}
}
