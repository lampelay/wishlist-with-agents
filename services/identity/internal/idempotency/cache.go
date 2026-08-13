// Package idempotency provides an in-memory idempotency cache for
// the slice-1 writer. The cache is keyed by (Idempotency-Key, route),
// stores the original response, and replays it on a repeat.
// In slice 1 this is in-memory only — surviving only the current
// process. SLICE 2 will replace this with a Redis-backed cache with
// a 24-hour TTL.
package idempotency

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Entry is a stored response.
type Entry struct {
	StatusCode int
	Body       []byte
	Headers    map[string]string
	StoredAt   time.Time
}

// Cache is the in-memory store. Safe for concurrent use.
type Cache struct {
	mu      sync.Mutex
	entries map[string]Entry
	now     func() time.Time
	ttl     time.Duration
}

// New returns a Cache with the given TTL. ttl is the lifetime of an
// entry from StoredAt. 0 disables expiry (tests).
func New(ttl time.Duration) *Cache {
	return &Cache{
		entries: make(map[string]Entry),
		now:     time.Now,
		ttl:     ttl,
	}
}

// Lookup returns the cached entry for (key, route), or nil if absent.
// Same key + different request hash returns a sentinel error.
func (c *Cache) Lookup(key, route string, requestHash string) (*Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	full := makeKey(key, route)
	entry, ok := c.entries[full]
	if !ok {
		return nil, nil
	}
	if c.ttl > 0 && c.now().Sub(entry.StoredAt) > c.ttl {
		delete(c.entries, full)
		return nil, nil
	}
	if entry.Headers["X-Request-Hash"] != requestHash {
		return nil, ErrConflict
	}
	return &entry, nil
}

// Store saves the entry for (key, route).
func (c *Cache) Store(key, route string, requestHash string, entry Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry.Headers == nil {
		entry.Headers = map[string]string{}
	}
	entry.Headers["X-Request-Hash"] = requestHash
	entry.StoredAt = c.now()
	c.entries[makeKey(key, route)] = entry
}

// HashRequest returns a stable hash of the request body.
func HashRequest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func makeKey(key, route string) string {
	return key + "|" + route
}

// ErrConflict is returned when the same key is used with a different
// request body. The HTTP adapter maps it to 409 idempotency-conflict.
var ErrConflict = &idemError{msg: "idempotency key reuse with different request body"}

type idemError struct{ msg string }

func (e *idemError) Error() string { return e.msg }
