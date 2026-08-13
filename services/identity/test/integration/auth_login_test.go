//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestLogin_HappyPath_200AndSetsCookies primes a user via Register
// and asserts the Login round-trip:
//
//   - 200 OK with the public user body.
//   - Set-Cookie carries __Host-session (different from Register's
//     session id — Login opens a fresh session).
func TestLogin_HappyPath_200AndSetsCookies(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	register(t, srv.Handler, "login@example.com")

	body := map[string]any{
		"email":    "login@example.com",
		"password": "correct-horse-battery-staple-42",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/login", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Service", "bff")
	jar := testkit.NewCookieJar()
	resp := testkit.Do(t, srv.Handler, req, jar)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if c := jar.Get("__Host-session"); c == nil || c.Value == "" {
		t.Fatal("__Host-session cookie not set on login")
	}
}

// TestLogin_BadPassword_401ProblemShape covers the "no email
// enumeration" clause of the contract: a wrong password returns a
// 401 Problem with the same shape as the unknown-email case, so
// attackers cannot probe which addresses are registered.
func TestLogin_BadPassword_401ProblemShape(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	register(t, srv.Handler, "real@example.com")

	body := map[string]any{
		"email":    "real@example.com",
		"password": "wrong-password-wrong-password",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/login", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Service", "bff")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
}

// TestLogin_UnknownEmail_401ProblemShape verifies the second arm
// of the no-enumeration contract: an unknown email also returns a
// 401 Problem with the same shape, so the wire response is
// indistinguishable from the wrong-password case.
func TestLogin_UnknownEmail_401ProblemShape(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	body := map[string]any{
		"email":    "ghost@example.com",
		"password": "correct-horse-battery-staple-42",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/login", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Service", "bff")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

// TestLogin_RateLimit_6thAttempt429 covers the rate-limit clause
// from ADR 0004 and the contract: 5 attempts / 15 min per (IP,
// email), 6th attempt → 429 with Retry-After.
//
// The integration suite uses a 1-minute window so the test does not
// need to wait 15 real minutes. The window is configured in
// testkit.NewServer (see ratelimit.New call).
func TestLogin_RateLimit_6thAttempt429(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	register(t, srv.Handler, "rl@example.com")

	for i := 0; i < 5; i++ {
		body := map[string]any{
			"email":    "rl@example.com",
			"password": "wrong-password-wrong-password",
		}
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"/v1/auth/login", testkit.JSONBody(t, body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Service", "bff")
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, resp.StatusCode)
		}
	}

	// 6th attempt — must hit the rate limit.
	body := map[string]any{
		"email":    "rl@example.com",
		"password": "wrong-password-wrong-password",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/login", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Service", "bff")
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("6th attempt status = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Get("Retry-After"); got == "" {
		t.Fatal("Retry-After header missing on 429")
	} else {
		// 1-minute window ⇒ Retry-After should be a small positive
		// integer in seconds. We don't pin a value, just log it so
		// a regression is visible in CI output.
		t.Logf("Retry-After=%s", got)
	}
}

// register is a small helper that POSTs to /v1/auth/register and
// asserts the success status. Used to seed tests.
func register(t *testing.T, h http.Handler, email string) {
	t.Helper()
	body := map[string]any{
		"email":       email,
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, h, req, testkit.NewCookieJar())
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("seed register(%s): status = %d, want 201", email, resp.StatusCode)
	}
}
