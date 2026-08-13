//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestLogout_204ThenMe_401 covers the slice-1 logout flow:
//
//   - POST /v1/auth/logout returns 204 and clears the cookie.
//   - A subsequent GET /v1/users/me with the now-cleared cookie
//     returns 401.
//
// The test primes a user via Register (which already sets a cookie),
// then logs out and asserts /me rejects.
func TestLogout_204ThenMe_401(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	registerJar := testkit.NewCookieJar()

	// 1. Register to mint a session.
	body := map[string]any{
		"email":       "logout@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, registerJar)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: status = %d, want 201", resp.StatusCode)
	}
	sessionCookie := registerJar.Get("__Host-session")
	csrfCookie := registerJar.Get("__Host-csrf")
	if sessionCookie == nil || csrfCookie == nil {
		t.Fatal("register did not set both session and csrf cookies")
	}

	// 2. Logout.
	logoutReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/logout", nil)
	logoutReq.Header.Set("X-CSRF-Token", csrfCookie.Value)
	logoutReq.AddCookie(sessionCookie)
	logoutResp := testkit.Do(t, srv.Handler, logoutReq, testkit.NewCookieJar())
	defer logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: status = %d, want 204", logoutResp.StatusCode)
	}

	// 3. /v1/users/me with the now-revoked session must 401.
	meReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"/v1/users/me", nil)
	meReq.Header.Set("X-CSRF-Token", csrfCookie.Value)
	meReq.AddCookie(sessionCookie)
	meResp := testkit.Do(t, srv.Handler, meReq, testkit.NewCookieJar())
	defer meResp.Body.Close()
	if meResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/me after logout: status = %d, want 401", meResp.StatusCode)
	}
}
