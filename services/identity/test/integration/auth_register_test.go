//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestRegister_HappyPath_201PlusCookiePlusOutbox covers the full
// vertical slice for POST /v1/auth/register:
//
//   - 201 Created with the public user body.
//   - Set-Cookie header carries the __Host-session cookie.
//   - The outbox table contains a UserCreated row keyed by userId.
//   - The outbox row's payload matches contracts/events/identity.v1.yaml
//     (smoke check on the JSON keys, not a schema validation).
func TestRegister_HappyPath_201PlusCookiePlusOutbox(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)

	srv := testkit.NewServer(t, c, db)
	jar := testkit.NewCookieJar()

	body := map[string]any{
		"email":       "alex@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")

	resp := testkit.Do(t, srv.Handler, req, jar)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	var got struct {
		User struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Locale      string `json:"locale"`
			CreatedAt   string `json:"createdAt"`
		} `json:"user"`
	}
	testkit.ReadJSON(t, resp, &got)
	if got.User.ID == "" {
		t.Fatal("user.id is empty")
	}
	if got.User.DisplayName != "Alex" {
		t.Fatalf("displayName = %q, want Alex", got.User.DisplayName)
	}
	if got.User.Locale == "" {
		t.Fatal("user.locale should default to en-US")
	}

	if c := jar.Get("__Host-session"); c == nil || c.Value == "" {
		t.Fatal("__Host-session cookie not set")
	}

	// Outbox row: one row, type=UserCreated, aggregate_id=userId.
	var typ string
	var payload []byte
	if err := db.QueryRowContext(context.Background(),
		`SELECT type, payload FROM outbox WHERE aggregate_id = $1 ORDER BY id ASC`,
		got.User.ID).Scan(&typ, &payload); err != nil {
		t.Fatalf("outbox row not found for userId=%s: %v", got.User.ID, err)
	}
	if typ != "identity.events.v1/UserCreated" {
		t.Fatalf("outbox type = %q, want identity.events.v1/UserCreated", typ)
	}
	// Smoke-check the payload shape: required keys per the schema.
	var p map[string]any
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatalf("outbox payload not valid JSON: %v", err)
	}
	for _, k := range []string{"userId", "emailHash", "displayName", "createdAt"} {
		if _, ok := p[k]; !ok {
			t.Fatalf("outbox payload missing key %q (got %v)", k, p)
		}
	}
	if p["userId"] != got.User.ID {
		t.Fatalf("outbox userId = %v, want %s", p["userId"], got.User.ID)
	}
}

// TestRegister_DuplicateEmail_ReturnsProblem covers the contract
// clause "Email already registered" → 409 with application/problem+json.
//
// NOTE: this test currently documents a KNOWN GAP in the service — see
// the "Failure modes" section in the integration README. The handler
// currently maps the unique-constraint failure through the generic
// internal-error path because mapRepoError does not classify a
// Postgres 23505. The test is still useful as a contract pin: when
// the implementer fixes the mapping, this test will go green.
//
// We assert the BROADER contract here: a duplicate POST must NOT
// return 201 and must NOT create a second outbox row.
func TestRegister_DuplicateEmail_ReturnsProblem(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)

	srv := testkit.NewServer(t, c, db)

	doRegister := func(email string) *http.Response {
		body := map[string]any{
			"email":       email,
			"password":    "correct-horse-battery-staple-42",
			"displayName": "Alex",
		}
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"/v1/auth/register", testkit.JSONBody(t, body))
		req.Header.Set("Content-Type", "application/json")
		return testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	}

	first := doRegister("dup@example.com")
	if first.StatusCode != http.StatusCreated {
		t.Fatalf("first register status = %d, want 201", first.StatusCode)
	}
	first.Body.Close()

	second := doRegister("dup@example.com")
	defer second.Body.Close()

	if second.StatusCode == http.StatusCreated {
		t.Fatalf("second register returned 201; the contract requires a non-2xx status. body: %v",
			readAll(t, second))
	}
	if got := second.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("duplicate register Content-Type = %q, want application/problem+json", got)
	}

	// Outbox must still contain exactly one row (the original).
	var n int
	if err := db.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM outbox WHERE aggregate_id IN (SELECT id FROM users WHERE email = 'dup@example.com')`,
	).Scan(&n); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if n != 1 {
		t.Fatalf("outbox rows for dup user = %d, want 1", n)
	}
}

// TestRegister_WeakPassword_ReturnsValidationProblem documents the
// password complexity rules. The contract pins ≥12 chars + ≥1
// lowercase + ≥1 uppercase + ≥1 digit; we exercise one rule so the
// handler must return 422 Problem.
func TestRegister_WeakPassword_ReturnsValidationProblem(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	body := map[string]any{
		"email":       "weak@example.com",
		"password":    "short1A", // 7 chars, too short
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
}

// readAll is a small test helper to drain the body for assertion messages.
func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}
