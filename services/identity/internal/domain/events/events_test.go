package events_test

import (
	"testing"

	"github.com/wishlist/identity/internal/domain/events"
)

func TestEmailHash_StableLowercase(t *testing.T) {
	t.Parallel()
	a, err := events.EmailHash("Alex@Example.com")
	if err != nil {
		t.Fatalf("EmailHash: %v", err)
	}
	b, err := events.EmailHash("alex@example.com")
	if err != nil {
		t.Fatalf("EmailHash: %v", err)
	}
	if a != b {
		t.Fatalf("hash differs between case-folded inputs: %s vs %s", a, b)
	}
	if len(a) != 64 {
		t.Fatalf("hash should be 64 hex chars (sha256), got %d", len(a))
	}
}

func TestEmailHash_Empty(t *testing.T) {
	t.Parallel()
	if _, err := events.EmailHash(""); err == nil {
		t.Fatal("empty email should fail")
	}
}
