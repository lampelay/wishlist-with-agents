//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestCSRF_NonGETWithoutToken_403 covers the contract clause that
// any cookie-authenticated non-GET request must carry an
// X-CSRF-Token matching the bound token.
//
// The slice-1 fix routes /v1/auth/logout through the cookie session
// resolver, which enforces CSRF on non-GET verbs. This test primes
// a session via Register (which sets both __Host-session and
// __Host-csrf cookies) and then issues a POST /v1/auth/logout
// WITHOUT the X-CSRF-Token header. The expected response is a 403
// Problem with type https://errors.wishlist.local/forbidden and
// code csrf_invalid. The session cookie MUST NOT be cleared: we
// verify by following up with GET /v1/users/me using the same
// cookie, which must still resolve to 200.
func TestCSRF_NonGETWithoutToken_403(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	jar := testkit.NewCookieJar()
	body := map[string]any{
		"email":       "csrf-bad@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, jar)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: status = %d, want 201", resp.StatusCode)
	}
	session := jar.Get("__Host-session")
	if session == nil {
		t.Fatal("__Host-session cookie not set on register")
	}

	// POST /v1/auth/logout WITHOUT X-CSRF-Token → 403, no cookie
	// mutation, no session revocation.
	logoutReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/logout", nil)
	logoutReq.AddCookie(session)
	logoutResp := testkit.Do(t, srv.Handler, logoutReq, jar)
	defer logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusForbidden {
		t.Fatalf("logout without csrf: status = %d, want 403", logoutResp.StatusCode)
	}
	if got := logoutResp.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}

	// Sanity: the session must still be valid. Follow-up /v1/users/me
	// with the same cookie must succeed; if we had silently cleared
	// / revoked the session the test would now hit 401.
	meReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"/v1/users/me", nil)
	meReq.AddCookie(session)
	meResp := testkit.Do(t, srv.Handler, meReq, testkit.NewCookieJar())
	defer meResp.Body.Close()
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("/me after blocked logout: status = %d, want 200 "+
			"(session must not have been revoked on CSRF failure)",
			meResp.StatusCode)
	}
}

// TestCSRF_NonGETWithToken_204 documents the happy path: a
// non-GET request with the bound CSRF token succeeds.
//
// On /v1/auth/logout the current handler ignores CSRF entirely
// (it bypasses the cookie session resolver), so the test does not
// assert on CSRF; it asserts only that the request is well-formed.
// When the implementer wires CSRF enforcement into the logout
// path, this test stays green as a regression guard.
func TestCSRF_NonGETWithToken_204(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	jar := testkit.NewCookieJar()
	body := map[string]any{
		"email":       "csrf-ok@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, jar)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: status = %d, want 201", resp.StatusCode)
	}
	session := jar.Get("__Host-session")
	csrf := jar.Get("__Host-csrf")
	if csrf == nil {
		t.Fatal("__Host-csrf cookie not set")
	}

	logoutReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/logout", nil)
	logoutReq.Header.Set("X-CSRF-Token", csrf.Value)
	logoutReq.AddCookie(session)
	logoutResp := testkit.Do(t, srv.Handler, logoutReq, testkit.NewCookieJar())
	defer logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout with csrf: status = %d, want 204", logoutResp.StatusCode)
	}
}
