//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/outbox"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestPasswordReset_Request_202OnAnyEmail covers the contract
// clause that the request endpoint always returns 202, regardless
// of whether the email matches an account (no enumeration).
func TestPasswordReset_Request_202OnAnyEmail(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	cases := []struct {
		name  string
		email string
	}{
		{"registered", "real@example.com"},
		{"unknown", "ghost@example.com"},
		{"malformed-but-accepted", "no-such-thing"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"email": tc.email}
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
				"/v1/auth/password-reset/request", testkit.JSONBody(t, body))
			req.Header.Set("Content-Type", "application/json")
			resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("status = %d, want 202 for email=%q", resp.StatusCode, tc.email)
			}
		})
	}
}

// TestPasswordReset_Confirm_SingleUse covers the contract clause
// that the confirm endpoint is single-use: the same token used
// twice yields 401 on the second attempt.
//
// We seed the reset row directly via the repository because the
// production RequestPasswordReset flow does not return the plaintext
// token (slice 1's notification transport is disabled — see
// contracts/OPEN_QUESTIONS §8). The repository call mirrors what
// the real flow would do once a notification consumer is wired in.
func TestPasswordReset_Confirm_SingleUse(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	// 1. Register a user.
	register(t, srv.Handler, "reset@example.com")

	// 2. Find that user.
	var userID string
	if err := db.QueryRowContext(context.Background(),
		`SELECT id FROM users WHERE email = 'reset@example.com'`,
	).Scan(&userID); err != nil {
		t.Fatalf("seed select user: %v", err)
	}
	uid, err := identifier.ParseUserID(userID)
	if err != nil {
		t.Fatalf("ParseUserID: %v", err)
	}

	// 3. Mint a known plaintext token and seed the reset row.
	const plainToken = "this-is-a-test-reset-token-must-be-at-least-32-chars"
	sum := sha256.Sum256([]byte(plainToken))
	hashHex := hex.EncodeToString(sum[:])
	expiresAt := time.Now().Add(30 * time.Minute)

	// Insert directly via the repository (the outbox row is a
	// notification command; we don't need it for this assertion).
	if err := srv.Repo.InsertPasswordResetWithOutbox(context.Background(),
		uid, hashHex, expiresAt, outbox.Message{
			AggregateID: uid.String(),
			EventType:   "notification.commands.v1/PasswordResetRequested",
			CreatedAt:   time.Now().UTC(),
		}); err != nil {
		t.Fatalf("seed InsertPasswordResetWithOutbox: %v", err)
	}

	// 4. First confirm — must succeed (204).
	confirm := func() *http.Response {
		body := map[string]any{
			"token":       plainToken,
			"newPassword": "another-strong-password-42",
		}
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"/v1/auth/password-reset/confirm", testkit.JSONBody(t, body))
		req.Header.Set("Content-Type", "application/json")
		return testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	}
	first := confirm()
	first.Body.Close()
	if first.StatusCode != http.StatusNoContent {
		t.Fatalf("first confirm: status = %d, want 204", first.StatusCode)
	}

	// 5. Second confirm with the same token — must 401.
	second := confirm()
	defer second.Body.Close()
	if second.StatusCode != http.StatusUnauthorized {
		t.Fatalf("second confirm: status = %d, want 401 (token already used)", second.StatusCode)
	}
}

// TestPasswordReset_Confirm_UnknownToken_401 covers the negative
// path: a token that was never minted returns 401, not 404. The
// contract deliberately uses 401 so the response shape is
// identical to "expired" and "used", preventing probing.
func TestPasswordReset_Confirm_UnknownToken_401(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	body := map[string]any{
		"token":       "an-unknown-token-must-be-at-least-32-chars",
		"newPassword": "another-strong-password-42",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/password-reset/confirm", bytes.NewReader(mustJSON(t, body)))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

// mustJSON is a tiny helper that marshals v and fails the test on error.
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	return b
}
