// Package identifier provides the opaque ID type used across the
// service. The wire format is a Crockford-base32 ULID so the IDs are
// sortable by time and safe to put in URLs.
package identifier

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/oklog/ulid/v2"
)

// UserID is the opaque user identifier exposed in the API.
type UserID string

// SessionID is the opaque session-cookie value.
type SessionID string

// PasswordResetID is the database id of a password_reset_tokens row.
type PasswordResetID string

// MessageID is the per-message id used by the outbox and the inbox
// dedup table on the consumer side.
type MessageID string

// The ULID pattern from the contract (see contracts/openapi/identity.yaml
// UserId.pattern).
var ulidPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

// ParseUserID validates a string against the ULID shape and returns
// a UserID. Empty is invalid; the contract stores IDs as opaque strings.
func ParseUserID(s string) (UserID, error) {
	if s == "" {
		return "", errors.New("empty user id")
	}
	if !ulidPattern.MatchString(s) {
		return "", fmt.Errorf("invalid user id format: %q", s)
	}
	return UserID(s), nil
}

// ParseSessionID validates a session cookie value. Per the contract
// the session id is a 128-bit random value encoded as base64url
// (22 chars at 6 bits/char, no padding). We accept a permissive range
// to avoid coupling the cookie shape to the internal length, but at
// minimum 16 chars.
func ParseSessionID(s string) (SessionID, error) {
	if len(s) < 16 || len(s) > 128 {
		return "", errors.New("invalid session id length")
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || (r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return "", errors.New("invalid session id character")
		}
	}
	return SessionID(s), nil
}

// NewUserID mints a fresh ULID. The entropy + timestamp source is
// provided by oklog/ulid; it is monotonic-safe by default.
func NewUserID() UserID {
	return UserID(ulid.Make().String())
}

// NewMessageID mints a fresh ULID for an outbox message.
func NewMessageID() MessageID {
	return MessageID(ulid.Make().String())
}

// String renders the id as a string for logging.
func (u UserID) String() string     { return string(u) }
func (s SessionID) String() string  { return string(s) }
func (m MessageID) String() string  { return string(m) }
func (p PasswordResetID) String() string { return string(p) }
