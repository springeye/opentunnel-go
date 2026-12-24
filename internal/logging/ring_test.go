// The ring's seq-numbered reads: Tail/All must be safe to run next to
// concurrent recording, and every entry a unique, increasing seq.
package logging

import (
	"io"
	"log/slog"
	"sync"
	"testing"
)

func TestRingConcurrentTailAndRecord(t *testing.T) {
	ring := NewRing(2000, "info")
	logger := slog.New(ring.Fanout(slog.NewTextHandler(io.Discard, nil)))

	const writers, perWriter = 8, 200
	var writersWG, readersWG sync.WaitGroup
	stop := make(chan struct{})
	// Readers hammer Tail (the logs endpoint's incremental fetch)
	// while the writers record.
	for range 4 {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
					entries := ring.Tail(0)
					for i := 1; i < len(entries); i++ {
						if entries[i].Seq <= entries[i-1].Seq {
							t.Errorf("Tail returned non-increasing seqs: %d then %d", entries[i-1].Seq, entries[i].Seq)
							return
						}
					}
				}
			}
		}()
	}
	for range writers {
		writersWG.Add(1)
		go func() {
			defer writersWG.Done()
			for i := range perWriter {
				logger.Info("writer line", "writer", 1, "i", i)
			}
		}()
	}
	writersWG.Wait()
	close(stop)
	readersWG.Wait()

	entries := ring.All()
	if len(entries) != writers*perWriter {
		t.Fatalf("ring holds %d entries, want %d", len(entries), writers*perWriter)
	}
	for i, e := range entries {
		if e.Seq != int64(i+1) {
			t.Fatalf("entry %d has seq %d, want %d", i, e.Seq, i+1)
		}
	}
}
