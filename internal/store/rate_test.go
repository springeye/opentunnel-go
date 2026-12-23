// GCRA storage semantics and the trusted-proxy/CIDR helpers, ported
// from the upstream store.rs take_rate tests and limits.rs unit tests.
package store

import (
	"context"
	"sync"
	"testing"
)

// rateAll is TakeRate returning just the verdict.
func rateAll(t *testing.T, s *Store, key string, now, interval, tolerance int64) (bool, int64) {
	t.Helper()
	v, err := s.TakeRate(context.Background(), key, now, interval, tolerance)
	if err != nil {
		t.Fatalf("TakeRate: %v", err)
	}
	return v.Allowed, v.RetryAfterMS
}

func TestRatesAllowABurstThenOnePerInterval(t *testing.T) {
	s, _ := openTemp(t)
	// interval 50 ms, burst 3 (tolerance 100 ms).
	allowed, _ := rateAll(t, s, "k", 1_000, 50, 100)
	if !allowed {
		t.Fatal("first not allowed")
	}
	allowed, _ = rateAll(t, s, "k", 1_000, 50, 100)
	if !allowed {
		t.Fatal("second not allowed")
	}
	allowed, _ = rateAll(t, s, "k", 1_000, 50, 100)
	if !allowed {
		t.Fatal("third not allowed")
	}
	allowed, retry := rateAll(t, s, "k", 1_000, 50, 100)
	if allowed {
		t.Fatal("fourth allowed within the same instant")
	}
	if retry != 50 {
		t.Fatalf("retry after = %d, want 50", retry)
	}
	allowed, _ = rateAll(t, s, "k", 1_040, 50, 100)
	if allowed {
		t.Fatal("allowed before the budget has room")
	}
	allowed, _ = rateAll(t, s, "k", 1_050, 50, 100)
	if !allowed {
		t.Fatal("not allowed exactly one interval later")
	}
	allowed, _ = rateAll(t, s, "k", 1_050, 50, 100)
	if allowed {
		t.Fatal("double take in one interval")
	}
	allowed, _ = rateAll(t, s, "k", 1_100, 50, 100)
	if !allowed {
		t.Fatal("not allowed a further interval later")
	}
	// Other keys have their own budget.
	allowed, _ = rateAll(t, s, "other", 1_000, 50, 100)
	if !allowed {
		t.Fatal("other key limited")
	}
}

func TestRatesNoOverIssueUnderConcurrency(t *testing.T) {
	s, _ := openTemp(t)
	// Burst 5 at t=5000: exactly five of ten concurrent takes may
	// pass (upstream store.rs's concurrent test).
	const burst = 5
	var mu sync.Mutex
	var allowedCount int
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := s.TakeRate(context.Background(), "new", 5_000, 1_000, 4_000)
			if err != nil {
				t.Errorf("TakeRate: %v", err)
				return
			}
			if v.Allowed {
				mu.Lock()
				allowedCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowedCount != burst {
		t.Fatalf("allowed %d of 10 concurrent takes, want %d", allowedCount, burst)
	}
	// Every later take is limited until an interval passed.
	if allowed, _ := rateAll(t, s, "new", 5_100, 1_000, 4_000); allowed {
		t.Fatal("allowed right after the burst")
	}
	if allowed, _ := rateAll(t, s, "new", 6_000, 1_000, 4_000); !allowed {
		t.Fatal("not allowed an interval later")
	}
}

func TestPruneRateLimits(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.TakeRate(context.Background(), "old", 1_000, 100, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TakeRate(context.Background(), "new", 1_000, 100, 200); err != nil {
		t.Fatal(err)
	}
	// The "old" row's budget (tat 1_300) is full again before 1_400;
	// "new" (a fresh key, tat 1_100) counts for longer.
	n, err := s.PruneRateLimits(context.Background(), 1_400)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if n < 1 {
		t.Fatalf("pruned %d rows, want at least 1", n)
	}
	// Whatever was pruned behaves like a new key again.
	if allowed, _ := rateAll(t, s, "old", 5_000, 100, 200); !allowed {
		t.Fatal("pruned key still limited")
	}
}
