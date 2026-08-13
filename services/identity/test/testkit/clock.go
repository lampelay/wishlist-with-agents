// Package testkit contains test-only helpers used by the identity test
// suites. It is NOT imported by production code. The helpers live in
// `test/testkit` so the unit suite stays runnable with stdlib alone
// (the implementer's `go test ./test/unit/...` invocation).
//
// What lives here:
//
//   - A fake clock so domain tests can advance time deterministically.
//   - A ULID validator (so tests don't need to import the real generator).
//   - A small HTTP fixture builder so integration tests don't duplicate
//     net/http plumbing.
//
// What does NOT live here:
//
//   - A real ULID generator (that is product code; tests import it from
//     the package the implementer lands it under, expected at
//     internal/domain/idgen).
//   - A real password hasher (product code; tests import it from
//     internal/domain/password).
//   - Any value-object replacement. Per the microservice-testing skill,
//     we never mock our own value objects.
package testkit

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// FixedClock is a deterministic clock for unit tests. It is goroutine-safe.
type FixedClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFixedClock returns a clock pinned at t.
func NewFixedClock(t time.Time) *FixedClock { return &FixedClock{now: t} }

// Now returns the pinned time.
func (c *FixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward by d.
func (c *FixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Set pins the clock to t.
func (c *FixedClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// Clock is the minimum surface domain code uses. Production uses time.Now;
// tests inject a FixedClock.
type Clock interface {
	Now() time.Time
}

// SystemClock is the production clock. Tests do not use it.
type SystemClock struct{}

// Now returns time.Now().UTC().
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// ---------- ULID validation (production generates, tests validate) ----------

// IsValidULID returns true iff s is exactly 26 chars from the Crockford
// base32 alphabet (the alphabet excludes I, L, O, U per Crockford RFC).
// It does NOT validate the timestamp or monotonic bits — those are the
// generator's contract. The regex from contracts/openapi/identity.yaml
// (`^[0-9A-HJKMNP-TV-Z]{26}$`) is what we mirror here in code.
func IsValidULID(s string) bool {
	if len(s) != 26 {
		return false
	}
	for i := 0; i < 26; i++ {
		c := s[i]
		// Crockford excludes I, L, O, U; the regex above also excludes 'I' and 'L'
		// but accepts 'O' (no, it doesn't: the regex range 'N-P' skips 'O').
		ok := (c >= '0' && c <= '9') ||
			(c >= 'A' && c <= 'H') ||
			(c >= 'J' && c <= 'K') ||
			(c >= 'M' && c <= 'N') ||
			(c >= 'P' && c <= 'T') ||
			c == 'V' || c == 'W' || c == 'X' || c == 'Y' || c == 'Z'
		if !ok {
			return false
		}
	}
	return true
}

// RandomHex returns n bytes of random data hex-encoded. Tests use it for
// opaque tokens (session ids, CSRF tokens, password-reset token ids).
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("testkit: rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}
