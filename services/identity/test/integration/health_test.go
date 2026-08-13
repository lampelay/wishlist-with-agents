//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestHealth_Healthz_Always200 documents the contract rule for
// liveness: /healthz MUST return 200 regardless of dependency
// state. The kubelet livenessProbe must not crash the pod over a
// transient downstream issue.
func TestHealth_Healthz_Always200(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	srv := testkit.NewServer(t, c, db)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil)
	resp := testkit.Do(t, srv.Handler, req, nil)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", resp.StatusCode)
	}
}

// TestHealth_Readyz_200WhenDependenciesUp documents the readiness
// rule: /readyz returns 200 only when Postgres + Redis + JWKS
// cache are reachable. The integration suite starts with all three
// healthy; we assert the happy path here.
func TestHealth_Readyz_200WhenDependenciesUp(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	srv := testkit.NewServer(t, c, db)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil)
	resp := testkit.Do(t, srv.Handler, req, nil)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/readyz status = %d, want 200", resp.StatusCode)
	}
}

// TestHealth_Readyz_503WhenRedisDown documents the readiness rule
// in the failure direction: when Redis is unreachable, /readyz
// MUST return 503 so the load balancer stops sending traffic.
//
// DEFERRED in slice 1: the integration harness shares a single Redis
// container across the suite. Closing it in this test would break
// every subsequent test in the same `go test` run. A clean
// implementation would either:
//   - stand up a dedicated Redis container for this test, or
//   - inject a fake health.Check that always errors.
//
// Either lands with the dedicated health-probe harness in slice 2.
func TestHealth_Readyz_503WhenRedisDown(t *testing.T) {
	t.Skip("deferred: would need a dedicated Redis container to avoid breaking sibling tests")
}

// TestHealth_Startupz_200AfterMigrations documents the startup
// rule: /startupz returns 200 once the migration Job has run (the
// users table exists) AND the outbox is reachable.
func TestHealth_Startupz_200AfterMigrations(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	srv := testkit.NewServer(t, c, db)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/startupz", nil)
	resp := testkit.Do(t, srv.Handler, req, nil)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/startupz status = %d, want 200", resp.StatusCode)
	}
}
