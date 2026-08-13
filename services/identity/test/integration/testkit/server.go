//go:build integration

// Package testkit — server wiring.
//
// The integration suite does NOT shell out to `cmd/server`; it builds
// the handler graph in-process with the same dependencies the prod
// binary uses. This keeps the suite hermetic and lets each test tweak
// a single dependency (e.g. a fake publisher) without touching a
// process boundary.
package testkit

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wishlist/identity/internal/adapters/postgres"
	"github.com/wishlist/identity/internal/app"
	"github.com/wishlist/identity/internal/health"
	"github.com/wishlist/identity/internal/httpapi"
	"github.com/wishlist/identity/internal/idempotency"
	"github.com/wishlist/identity/internal/jwt"
	"github.com/wishlist/identity/internal/obs"
	"github.com/wishlist/identity/internal/ratelimit"
)

// Server holds a fully wired HTTP handler plus the test-visible
// dependencies tests can poke at.
type Server struct {
	Handler http.Handler
	DB      *sql.DB
	Repo    *postgres.Repository
	JWT     *jwt.Service
	Redis   *redis.Client
	Idem    *idempotency.Cache
	Limiter ratelimit.Limiter
}

// NewServer wires a handler graph equivalent to cmd/server, but
// pointed at the test infrastructure and with OTLP disabled. The
// returned Server is owned by t; t.Cleanup is not registered here,
// so tests that want teardown should call t.Cleanup(server.Close).
func NewServer(t *testing.T, c *Containers, db *sql.DB) *Server {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := postgres.NewRepository(db)
	jwtSvc := &jwt.Service{Keys: &jwt.PostgresKeyStore{DB: db}, Issuer: "identity-test"}

	// Bootstrap the JWT key so /internal/* works without a second
	// query against an empty table.
	if err := jwtSvc.BootstrapKey(ctx); err != nil {
		t.Fatalf("BootstrapKey: %v", err)
	}

	// Wire the application services.
	authSvc := &app.AuthService{
		Users:            repo,
		Sessions:         repo,
		PasswordResets:   repo,
		JWT:              jwtSvc,
		Now:              time.Now,
		SessionTTL:       24 * time.Hour,
		PasswordResetTTL: 30 * time.Minute,
	}
	userSvc := &app.UserService{
		Users:  repo,
		JWT:    jwtSvc,
		Now:    time.Now,
		JWTTTL: 5 * time.Minute,
	}

	// Idempotency cache (in-memory; same as prod slice-1 default).
	idem := idempotency.New(24 * time.Hour)

	// Rate limiter — Redis-backed per ADR 0004. The window is
	// tightened in tests so the 6th-attempt case runs in seconds.
	limiter := ratelimit.New(c.RedisClient, 5, 1*time.Minute)

	// Cookie session resolver shared by /v1/users/me and
	// /v1/auth/logout so both paths see the same CSRF enforcement.
	resolver := httpapi.NewCookieSessionResolver(repo, time.Now)

	logger := &obs.Logger{
		Logger: slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError})),
	}

	// Health handler wired with the same checks prod uses.
	healthHandler := httpapi.NewLiveHealthHandler()
	healthHandler.SetReady(func(ctx context.Context) health.Result {
		checks := []health.Check{
			health.Func{N: "postgres", F: func(ctx context.Context) error { return db.PingContext(ctx) }},
			health.Func{N: "redis", F: func(ctx context.Context) error { return c.RedisClient.Ping(ctx).Err() }},
			health.Func{N: "jwks", F: func(ctx context.Context) error {
				_, err := jwtSvc.ActivePublicKeys(ctx)
				return err
			}},
		}
		return health.RunAll(ctx, checks, time.Now())
	})
	healthHandler.SetStarted(func(ctx context.Context) health.Result {
		checks := []health.Check{
			health.Func{N: "db_schema", F: func(ctx context.Context) error {
				_, err := db.ExecContext(ctx, "SELECT 1 FROM users LIMIT 0")
				return err
			}},
			health.Func{N: "outbox_warm", F: func(ctx context.Context) error {
				_, err := repo.PendingCount(ctx)
				return err
			}},
		}
		return health.RunAll(ctx, checks, time.Now())
	})

	authHandler := &httpapi.AuthHandler{
		Auth:       authSvc,
		UserSvc:    userSvc,
		JWT:        jwtSvc,
		Idem:       idem,
		JWTTTL:     5 * time.Minute,
		SessionTTL: 24 * time.Hour,
		// Wire the same Redis-backed limiter the prod binary uses
		// so rate-limit tests reflect real semantics. The window
		// is configured above so TestLogin_RateLimit_6thAttempt429
		// completes in seconds.
		Limiter: limiter,
		// Wire the resolver so /v1/auth/logout actually runs the
		// CSRF check (the regression test TestCSRF_NonGETWithoutToken_403
		// fails without this).
		Resolver: resolver,
	}
	userHandler := &httpapi.UserHandler{
		Users:    userSvc,
		Auth:     authSvc,
		Resolver: resolver,
	}
	internalHandler := &httpapi.InternalHandler{
		Users:                   userSvc,
		Auth:                    authSvc,
		Verifier:                jwtSvc,
		AllowedContactAudiences: []string{"notification", "admin"},
	}
	jwtMW := httpapi.NewJWTMiddleware(jwtSvc, "identity")

	router := httpapi.NewRouter(httpapi.RouterConfig{
		Logger:          logger,
		HealthHandler:   healthHandler,
		AuthHandler:     authHandler,
		UserHandler:     userHandler,
		InternalHandler: internalHandler,
		JWTInternal:     jwtMW,
	})

	return &Server{
		Handler: router,
		DB:      db,
		Repo:    repo,
		JWT:     jwtSvc,
		Redis:   c.RedisClient,
		Idem:    idem,
		Limiter: limiter,
	}
}

// Close is a no-op; tests do not own the underlying containers. The
// suite-level SpinUp handles teardown.
func (s *Server) Close() {}
