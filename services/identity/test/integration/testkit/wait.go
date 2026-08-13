//go:build integration

package testkit

import (
	"context"
	"errors"
	"testing"
	"time"
)

// WaitFor polls `cond` every `interval` until it returns true or the
// deadline is reached. The implementation does NOT use `time.Sleep`
// in a loop with a fixed upper bound — it returns a context
// cancellation error so flaky tests surface the deadline, not a
// guessed wait.
//
// Use it for asynchronous waits the production code would observe
// via Kafka consumer / outbox row / metrics counter.
func WaitFor(t *testing.T, deadline time.Duration, interval time.Duration, cond func() (bool, error)) {
	t.Helper()
	if interval <= 0 {
		interval = 50 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			t.Fatalf("WaitFor: deadline %v exceeded", deadline)
			return
		default:
		}
		ok, err := cond()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitFor: condition error: %v", err)
			return
		}
		if ok {
			return
		}
		time.Sleep(interval)
	}
}
