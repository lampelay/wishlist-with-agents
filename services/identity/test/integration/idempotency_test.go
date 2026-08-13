//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestIdempotency_ReplayReturnsCachedResponse covers the contract
// clause: same Idempotency-Key + same body + same route → replayed
// response, Idempotency-Replayed: true.
//
// The test re-uses the same Idempotency-Key for the two POSTs to
// /v1/auth/register. The first POST must return 201 with
// Idempotency-Replayed: false; the second POST must return 201 with
// Idempotency-Replayed: true (and a different cookie because Login
// style replay is byte-equality).
//
// NOTE: a slice-1 caveat — the auth handler records the response
// body to the cache only AFTER the handler runs, so the second
// request must reach the same cache. The in-memory idempotency
// cache survives across requests in the same process.
func TestIdempotency_ReplayReturnsCachedResponse(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	body := map[string]any{
		"email":       "idem@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	doReq := func(idKey string) *http.Response {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"/v1/auth/register", testkit.JSONBody(t, body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", idKey)
		return testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	}

	first := doReq("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	defer first.Body.Close()
	if first.StatusCode != http.StatusCreated {
		t.Fatalf("first status = %d, want 201", first.StatusCode)
	}
	if got := first.Header.Get("Idempotency-Replayed"); got != "false" {
		t.Fatalf("first Idempotency-Replayed = %q, want false", got)
	}

	second := doReq("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	defer second.Body.Close()
	// The second POST MUST NOT create a second user.
	if second.StatusCode != http.StatusCreated {
		t.Fatalf("second status = %d, want 201 (replay)", second.StatusCode)
	}
	if got := second.Header.Get("Idempotency-Replayed"); got != "true" {
		t.Fatalf("second Idempotency-Replayed = %q, want true", got)
	}
}

// TestIdempotency_DifferentBodySameKey_409 covers the conflicting-
// body clause: same Idempotency-Key + different body → 409 Problem.
//
// The /v1/auth/password-reset/request endpoint is the natural
// candidate: it's idempotent in spirit (always returns 202) and
// the contract documents the conflict rule.
func TestIdempotency_DifferentBodySameKey_409(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	doReq := func(email, idKey string) *http.Response {
		body := map[string]any{"email": email}
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"/v1/auth/password-reset/request", testkit.JSONBody(t, body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", idKey)
		return testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	}

	first := doReq("first@example.com", "01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	first.Body.Close()
	if first.StatusCode != http.StatusAccepted {
		t.Fatalf("first status = %d, want 202", first.StatusCode)
	}

	second := doReq("second@example.com", "01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	defer second.Body.Close()
	if second.StatusCode != http.StatusConflict {
		t.Fatalf("second status = %d, want 409 idempotency-conflict", second.StatusCode)
	}
	if got := second.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
}
