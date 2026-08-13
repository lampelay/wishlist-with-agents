//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestJWT_InternalUsers_NoToken_401 covers the contract clause
// that /internal/users/{id} requires an internal-jwt. The middleware
// rejects unauthenticated requests with 401.
func TestJWT_InternalUsers_NoToken_401(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"/internal/users/01HQ3G4F2NA8E2W7XYZB3PNQ8K", nil)
	resp := testkit.Do(t, srv.Handler, req, nil)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/internal/users without token: status = %d, want 401", resp.StatusCode)
	}
}

// TestJWT_InternalUsers_WrongAudience_403 covers the audience
// gating: an internal-jwt with aud=wishlist MUST NOT be accepted by
// /internal/users/{id} (the middleware expects aud=identity).
func TestJWT_InternalUsers_WrongAudience_403(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tok, _, err := srv.JWT.IssueToken(ctx, uid, "wishlist", 5*time.Minute)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"/internal/users/01HQ3G4F2NA8E2W7XYZB3PNQ8K", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp := testkit.Do(t, srv.Handler, req, nil)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/internal/users with wrong aud: status = %d, want 401 or 403", resp.StatusCode)
	}
}

// TestJWT_InternalUsers_CorrectAudience_200 covers the happy
// path: an internal-jwt with aud=identity grants access to
// /internal/users/{id}.
func TestJWT_InternalUsers_CorrectAudience_200(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	// Seed a user via Register to populate the users table.
	body := map[string]any{
		"email":       "jwthappy@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	regReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	regReq.Header.Set("Content-Type", "application/json")
	regResp := testkit.Do(t, srv.Handler, regReq, testkit.NewCookieJar())
	defer regResp.Body.Close()
	if regResp.StatusCode != http.StatusCreated {
		t.Fatalf("seed register: status = %d, want 201", regResp.StatusCode)
	}
	var got struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	testkit.ReadJSON(t, regResp, &got)

	uid, _ := identifier.ParseUserID(got.User.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tok, _, err := srv.JWT.IssueToken(ctx, uid, "identity", 5*time.Minute)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"/internal/users/"+got.User.ID, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp := testkit.Do(t, srv.Handler, req, nil)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/internal/users with right aud: status = %d, want 200", resp.StatusCode)
	}
	var body2 struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body2); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body2.ID != got.User.ID {
		t.Fatalf("body id = %q, want %q", body2.ID, got.User.ID)
	}
}
