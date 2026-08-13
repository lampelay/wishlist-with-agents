// Package outbox contains the relay that polls the outbox table
// and publishes batches to the broker. The relay is at-least-once:
// duplicates are handled by consumer-side inbox dedup.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/wishlist/identity/internal/adapters/broker"
	"github.com/wishlist/identity/internal/obs"
)

// MaxAttempts is the per-message retry budget before the row is
// moved to the DLQ table.
const MaxAttempts = 5

// BackoffBase is the initial backoff between retries. Doubles on
// each attempt up to BackoffMax.
const BackoffBase = 250 * time.Millisecond

// BackoffMax is the cap for the exponential backoff.
const BackoffMax = 10 * time.Second

// RetryBudget is the aggregate deadline for the relay loop.
const RetryBudget = 30 * time.Second

// Relay is the orchestrator: it claims batches, publishes them,
// and marks them sent.
type Relay struct {
	Repo      Repository
	Publisher broker.Publisher
	Log       *obs.Logger
	BatchSize int
	Now       func() time.Time
}

// Run is the main loop. It blocks until ctx is cancelled.
func (r *Relay) Run(ctx context.Context) error {
	if r.BatchSize <= 0 {
		r.BatchSize = 100
	}
	if r.Now == nil {
		r.Now = time.Now
	}
	if r.Log != nil {
		r.Log.Info("outbox relay starting", slog.Int("batch_size", r.BatchSize))
	}
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if r.Log != nil {
				r.Log.Info("outbox relay stopping")
			}
			return ctx.Err()
		case <-ticker.C:
			if err := r.tick(ctx); err != nil && !errors.Is(err, context.Canceled) {
				if r.Log != nil {
					r.Log.Warn("outbox relay tick failed", slog.Any("error", err))
				}
			}
		}
	}
}

// tick performs one poll-and-publish cycle.
func (r *Relay) tick(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, RetryBudget)
	defer cancel()
	records, err := r.Repo.ClaimBatch(cctx, r.BatchSize)
	if err != nil {
		return fmt.Errorf("claim: %w", err)
	}
	if len(records) == 0 {
		return nil
	}
	if err := r.publishWithRetry(cctx, records); err != nil {
		// Per-record failure: we've already retried inside
		// publishWithRetry. The remaining records are routed to DLQ.
		if r.Log != nil {
			r.Log.Error("outbox batch failed", slog.Int("count", len(records)), slog.Any("error", err))
		}
	}
	return nil
}

// publishWithRetry tries to publish the batch once. If the publish
// fails, we retry per-record with exponential backoff (so a single
// poison pill cannot stall the whole batch). Records that exceed
// MaxAttempts are moved to the DLQ.
func (r *Relay) publishWithRetry(ctx context.Context, records []Record) error {
	msgs := make([]broker.Message, len(records))
	for i, r := range records {
		msgs[i] = broker.Message{
			ID:          r.ID,
			AggregateID: r.AggregateID,
			Payload:     r.Payload,
			Headers:     r.Headers,
			CreatedAt:   r.CreatedAt,
		}
	}
	if err := r.Publisher.Publish(ctx, msgs); err == nil {
		ids := make([]string, len(records))
		for i, m := range records {
			ids[i] = m.ID
		}
		return r.Repo.MarkSent(ctx, ids)
	}
	// Whole-batch failure: retry per-record.
	var failed []string
	for _, rec := range records {
		brokMsg := broker.Message{
			ID:          rec.ID,
			AggregateID: rec.AggregateID,
			Payload:     rec.Payload,
			Headers:     rec.Headers,
			CreatedAt:   rec.CreatedAt,
		}
		ok := false
		for attempt := 0; attempt < MaxAttempts; attempt++ {
			if attempt > 0 {
				backoff := backoffDuration(attempt)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(backoff):
				}
			}
			if err := r.Publisher.Publish(ctx, []broker.Message{brokMsg}); err == nil {
				ok = true
				break
			}
		}
		if !ok {
			failed = append(failed, rec.ID)
		} else {
			_ = r.Repo.MarkSent(ctx, []string{rec.ID})
		}
	}
	if len(failed) == 0 {
		return nil
	}
	if err := r.Repo.Failed(ctx, failed, "max_attempts_exceeded"); err != nil {
		return fmt.Errorf("move to dlq: %w", err)
	}
	return errors.New("some records moved to dlq")
}

// backoffDuration returns the exponential backoff with a cap.
func backoffDuration(attempt int) time.Duration {
	d := BackoffBase << attempt
	if d > BackoffMax || d < 0 {
		return BackoffMax
	}
	return d
}
