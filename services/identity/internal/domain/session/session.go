// Package session holds the Session aggregate. Sessions are the
// cookie-shaped artifact that the BFF/server issue; the cookie value
// is opaque (128-bit random, base64url) and points at this row.
package session

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
)

// TTL bounds the lifespan of a session. The contract says 14 days
// sliding; the sliding part is enforced by Refresh on activity.
const (
	TTL                       = 14 * 24 * time.Hour
	CSRFTokenBytes            = 32
	SessionIDBytes            = 16 // 128 bits
	SessionIDEncodingBase64   = true
)

// Session is the cookie-shaped session row.
type Session struct {
	id         identifier.SessionID
	userID     identifier.UserID
	csrfToken  string
	createdAt  time.Time
	lastSeenAt time.Time
	expiresAt  time.Time
	revokedAt  *time.Time
	ip         net.IP
	userAgent  string
}

// New constructs a session for the given user. The session id and
// CSRF token are freshly minted.
func New(userID identifier.UserID, ip net.IP, userAgent string, now time.Time) (*Session, error) {
	sid, err := newOpaqueID()
	if err != nil {
		return nil, fmt.Errorf("mint session id: %w", err)
	}
	csrf, err := newOpaqueID()
	if err != nil {
		return nil, fmt.Errorf("mint csrf token: %w", err)
	}
	return &Session{
		id:         identifier.SessionID(sid),
		userID:     userID,
		csrfToken:  csrf,
		createdAt:  now,
		lastSeenAt: now,
		expiresAt:  now.Add(TTL),
		ip:         ip,
		userAgent:  userAgent,
	}, nil
}

// Reconstruct rebuilds a session from persistence. Used by the
// repository after SELECT.
func Reconstruct(id identifier.SessionID, userID identifier.UserID, csrfToken string, createdAt, lastSeenAt, expiresAt time.Time, revokedAt *time.Time, ip net.IP, userAgent string) *Session {
	return &Session{
		id:         id,
		userID:     userID,
		csrfToken:  csrfToken,
		createdAt:  createdAt,
		lastSeenAt: lastSeenAt,
		expiresAt:  expiresAt,
		revokedAt:  revokedAt,
		ip:         ip,
		userAgent:  userAgent,
	}
}

// Accessors.
func (s *Session) ID() identifier.SessionID { return s.id }
func (s *Session) UserID() identifier.UserID { return s.userID }
func (s *Session) CSRFToken() string { return s.csrfToken }
func (s *Session) CreatedAt() time.Time { return s.createdAt }
func (s *Session) LastSeenAt() time.Time { return s.lastSeenAt }
func (s *Session) ExpiresAt() time.Time { return s.expiresAt }
func (s *Session) RevokedAt() *time.Time { return s.revokedAt }
func (s *Session) IP() net.IP { return s.ip }
func (s *Session) UserAgent() string { return s.userAgent }

// IsActive reports whether the session can serve traffic.
func (s *Session) IsActive(now time.Time) bool {
	if s.revokedAt != nil {
		return false
	}
	if !now.Before(s.expiresAt) {
		return false
	}
	return true
}

// Touch advances the sliding TTL. The new expiry is min(now+TTL,
// original_expiry + TTL) — never extends beyond one full TTL from
// the original creation.
func (s *Session) Touch(now time.Time) {
	s.lastSeenAt = now
	ceiling := s.createdAt.Add(TTL)
	candidate := now.Add(TTL)
	if candidate.After(ceiling) {
		candidate = ceiling
	}
	if s.expiresAt.Before(candidate) {
		s.expiresAt = candidate
	}
}

// Revoke marks the session as revoked. Idempotent.
func (s *Session) Revoke(now time.Time) {
	if s.revokedAt != nil {
		return
	}
	s.revokedAt = &now
}

// CheckCSRF compares a client-supplied token against the stored one
// in constant time. The empty token is never accepted.
func (s *Session) CheckCSRF(supplied string) bool {
	if supplied == "" || s.csrfToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(supplied), []byte(s.csrfToken)) == 1
}

// newOpaqueID returns a 128-bit random value encoded as base64url
// without padding (22 chars).
func newOpaqueID() (string, error) {
	b := make([]byte, SessionIDBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ExtractFirstIP returns the first IP from a comma-separated X-Forwarded-For
// header, trimmed. Empty when no header is sent. The trust boundary
// is the ingress; this is for parseability only.
func ExtractFirstIP(forwardedFor string) string {
	if forwardedFor == "" {
		return ""
	}
	parts := strings.Split(forwardedFor, ",")
	return strings.TrimSpace(parts[0])
}

// Sanity: assert error sentinel remains stable across refactors.
var ErrNoSession = errors.New("session not found")
