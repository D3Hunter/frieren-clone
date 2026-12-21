package issuestats

import (
	"context"
	"sync"
	"time"
)

const syncInterval = 5 * time.Minute

// syncWorker keeps the credential in memory. Only run starts scans, so a
// rotation never overlaps the previous scan's outstanding database writes.
type syncWorker struct {
	mu     sync.Mutex
	token  string
	cancel context.CancelFunc
}

func (w *syncWorker) configured() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.token != ""
}

func (w *syncWorker) setToken(token string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.token == token {
		return
	}
	w.token = token
	if w.cancel != nil {
		w.cancel()
	}
}

func (w *syncWorker) run(ctx context.Context, interval time.Duration, scan func(context.Context, string)) {
	for ctx.Err() == nil {
		// The same cancellation wakes the idle worker and interrupts an active
		// scan. Read the token and install its cancel function atomically.
		pass, cancel := context.WithCancel(ctx)
		w.mu.Lock()
		token := w.token
		w.cancel = cancel
		w.mu.Unlock()

		if token == "" {
			<-pass.Done()
		} else {
			// Start the clock before scanning to maintain a five-minute cadence.
			// Long scans have at most one overdue tick.
			timer := time.NewTimer(interval)
			scan(pass, token)
			select {
			case <-pass.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
		cancel()
	}
}
