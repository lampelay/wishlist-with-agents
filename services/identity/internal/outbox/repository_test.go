package outbox_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/wishlist/identity/internal/outbox"
)

// fakeRepo is the in-memory implementation of outbox.Repository for
// tests. It mirrors the contract; we don't need a database.
type fakeRepo struct {
	mu      sync.Mutex
	rows    []outbox.Record
	nextID  int64
}

func (f *fakeRepo) InsertOutbox(ctx context.Context, msg outbox.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.rows = append(f.rows, outbox.Record{
		ID:          idstr(f.nextID),
		AggregateID: msg.AggregateID,
		EventType:   msg.EventType,
		Payload:     []byte(msg.Payload),
		Headers:     msg.Headers,
		CreatedAt:   msg.CreatedAt,
	})
	return nil
}

func (f *fakeRepo) ClaimBatch(ctx context.Context, limit int) ([]outbox.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []outbox.Record{}
	for _, r := range f.rows {
		if r.SentAt == nil {
			out = append(out, r)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeRepo) MarkSent(ctx context.Context, ids []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	idSet := map[string]bool{}
	for _, id := range ids {
		idSet[id] = true
	}
	now := time.Now().UTC()
	for i := range f.rows {
		if idSet[f.rows[i].ID] {
			f.rows[i].SentAt = &now
		}
	}
	return nil
}

func (f *fakeRepo) Failed(ctx context.Context, ids []string, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	idSet := map[string]bool{}
	for _, id := range ids {
		idSet[id] = true
	}
	out := f.rows[:0]
	for _, r := range f.rows {
		if !idSet[r.ID] {
			out = append(out, r)
		}
	}
	f.rows = out
	return nil
}

func (f *fakeRepo) LagSeconds(ctx context.Context) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.rows) == 0 {
		return 0, nil
	}
	oldest := f.rows[0].CreatedAt
	return time.Since(oldest).Seconds(), nil
}

func (f *fakeRepo) PendingCount(ctx context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.rows {
		if r.SentAt == nil {
			n++
		}
	}
	return n, nil
}

func idstr(n int64) string {
	return time.Unix(0, n).UTC().Format("150405")
}

func TestFakeRepo_InsertClaimMarkSent(t *testing.T) {
	t.Parallel()
	repo := &fakeRepo{}
	ctx := context.Background()
	if err := repo.InsertOutbox(ctx, outbox.Message{
		AggregateID: "u1",
		EventType:   "identity.events.v1/UserCreated",
		Payload:     json.RawMessage(`{"userId":"u1"}`),
		Headers:     map[string]string{"type": "x"},
		CreatedAt:   time.Now().UTC(),
	}); err != nil {
		t.Fatalf("InsertOutbox: %v", err)
	}
	batch, err := repo.ClaimBatch(ctx, 10)
	if err != nil {
		t.Fatalf("ClaimBatch: %v", err)
	}
	if len(batch) != 1 {
		t.Fatalf("expected 1 row, got %d", len(batch))
	}
	if err := repo.MarkSent(ctx, []string{batch[0].ID}); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	pending, err := repo.PendingCount(ctx)
	if err != nil {
		t.Fatalf("PendingCount: %v", err)
	}
	if pending != 0 {
		t.Fatalf("expected 0 pending, got %d", pending)
	}
}
