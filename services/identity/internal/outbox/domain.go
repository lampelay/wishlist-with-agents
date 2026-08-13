// Package outbox defines the domain-side view of the outbox row.
// The row is the message that the relay will publish to the broker.
// The shape mirrors the persisted column layout; the binary
// representation (JSON envelope + headers) is already packaged at
// write time so the relay has no JSON work to do.
//
// This package is the *port* — the relay package depends on the
// port but not on any adapter. Adapters (postgres, broker) live in
// their own packages and import the port.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
)

// Message is the row written to the outbox table in the same
// transaction as the business change.
type Message struct {
	ID          string
	AggregateID string
	EventType   string
	Payload     json.RawMessage
	Headers     map[string]string
	CreatedAt   time.Time
	SentAt      *time.Time
}

// Record is the row as read from the DB (untyped IDs as strings).
type Record struct {
	ID          string
	AggregateID string
	EventType   string
	Payload     []byte
	Headers     map[string]string
	CreatedAt   time.Time
	SentAt      *time.Time
}

// Repository is the port that the application layer needs to write
// outbox rows. Implementations live in the postgres adapter.
type Repository interface {
	// InsertOutbox appends a new outbox row. The implementation MUST be
	// transactional: callers rely on the call being part of the same
	// DB transaction as the business change.
	InsertOutbox(ctx context.Context, msg Message) error
	// ClaimBatch locks `limit` rows with `FOR UPDATE SKIP LOCKED`
	// and returns them. The caller will publish and then call MarkSent.
	ClaimBatch(ctx context.Context, limit int) ([]Record, error)
	// MarkSent marks the given rows as published.
	MarkSent(ctx context.Context, ids []string) error
	// Failed moves rows that have been retried too many times to a
	// DLQ table. The relay uses this to keep the main table small.
	Failed(ctx context.Context, ids []string, reason string) error
	// LagSeconds returns the age of the oldest unsent row in seconds.
	// Used by the readiness probe and the lag metric.
	LagSeconds(ctx context.Context) (float64, error)
	// PendingCount returns the number of unsent rows.
	PendingCount(ctx context.Context) (int, error)
}

// ErrNotFound is returned by the adapters when a row is missing.
var ErrNotFound = errors.New("not found")

// StringFromIntID formats an int64 sequence id from the DB into a
// stable string for the WireMessageID column. The wire id is a ULID
// minted by the application, not the DB sequence.
func StringFromIntID(n int64) string { return strconv.FormatInt(n, 10) }

// AggregateIDForUser is the partition key for events keyed by userId.
func AggregateIDForUser(id identifier.UserID) string { return id.String() }
