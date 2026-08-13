package idempotency_test

import (
	"testing"
	"time"

	"github.com/wishlist/identity/internal/idempotency"
)

func TestStore_LookupRoundTrip(t *testing.T) {
	t.Parallel()
	c := idempotency.New(time.Hour)
	body := []byte(`{"user":"alex"}`)
	c.Store("key1", "/v1/auth/register", idempotency.HashRequest(body), idempotency.Entry{
		StatusCode: 201,
		Body:       body,
		Headers:    map[string]string{"Content-Type": "application/json"},
	})
	e, err := c.Lookup("key1", "/v1/auth/register", idempotency.HashRequest(body))
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if e == nil {
		t.Fatal("expected entry")
	}
	if e.StatusCode != 201 {
		t.Errorf("StatusCode: got %d, want 201", e.StatusCode)
	}
}

func TestLookup_DifferentBodyConflicts(t *testing.T) {
	t.Parallel()
	c := idempotency.New(time.Hour)
	body := []byte(`{"a":1}`)
	c.Store("key1", "/v1/auth/register", idempotency.HashRequest(body), idempotency.Entry{
		StatusCode: 201,
		Body:       body,
	})
	_, err := c.Lookup("key1", "/v1/auth/register", idempotency.HashRequest([]byte(`{"a":2}`)))
	if err != idempotency.ErrConflict {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestLookup_ExpiredIsAbsent(t *testing.T) {
	t.Parallel()
	c := idempotency.New(time.Millisecond)
	body := []byte(`{"a":1}`)
	c.Store("key1", "/v1/auth/register", idempotency.HashRequest(body), idempotency.Entry{
		StatusCode: 201,
		Body:       body,
	})
	time.Sleep(10 * time.Millisecond)
	e, err := c.Lookup("key1", "/v1/auth/register", idempotency.HashRequest(body))
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if e != nil {
		t.Fatal("expected absent entry after expiry")
	}
}
