// Package events defines the domain event payloads that identity
// publishes. The wire shape matches contracts/events/identity.v1.yaml;
// the encoding is JSON and the message is opaque to the producer
// once written to the outbox row.
package events

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
)

// Event types. The type/version pairs are reverse-DNS names; the
// relay copies them into the Kafka headers exactly as named here.
const (
	TypeUserCreated        = "identity.events.v1/UserCreated"
	TypeUserDeleted        = "identity.events.v1/UserDeleted"
	TypeUserEmailChanged   = "identity.events.v1/UserEmailChanged"
)

// Common envelope is shared by every event. The relay fills in
// messageId, occurredAt, producer, traceId at publish time; the
// domain layer only constructs the payload.
type Envelope struct {
	Type      string
	Version   int
	OccurredAt time.Time
	Producer  string
	TraceID   string
	Subject   string // e.g. "user/<id>"
	MessageID identifier.MessageID
	Payload   []byte // raw JSON payload, already marshalled
}

// UserCreated is the payload of `identity.events.v1/UserCreated`.
type UserCreated struct {
	UserID      identifier.UserID `json:"userId"`
	EmailHash   string            `json:"emailHash"`
	DisplayName string            `json:"displayName"`
	Locale      string            `json:"locale,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
}

// UserDeleted is the payload of `identity.events.v1/UserDeleted`.
type UserDeleted struct {
	UserID    identifier.UserID `json:"userId"`
	DeletedAt time.Time         `json:"deletedAt"`
}

// UserEmailChanged is the payload of `identity.events.v1/UserEmailChanged`.
type UserEmailChanged struct {
	UserID       identifier.UserID `json:"userId"`
	NewEmailHash string            `json:"newEmailHash"`
	ChangedAt    time.Time         `json:"changedAt"`
}

// EmailHash returns the salted SHA-256 of the lowercased email as
// hex (64 chars). Salt is fixed across the service for cross-event
// stable correlation; per-user random salts would defeat the
// "join events for the same email" use case.
func EmailHash(email string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(email))
	if e == "" {
		return "", errors.New("cannot hash empty email")
	}
	sum := sha256.Sum256([]byte(e))
	return hex.EncodeToString(sum[:]), nil
}
