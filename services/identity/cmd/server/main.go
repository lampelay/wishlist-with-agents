// Command server runs the HTTP server for the identity service.
package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wishlist/identity/internal/adapters/broker"
	"github.com/wishlist/identity/internal/adapters/postgres"
	redisadapter "github.com/wishlist/identity/internal/adapters/redis"
	"github.com/wishlist/identity/internal/app"
	"github.com/wishlist/identity/internal/config"
	"github.com/wishlist/identity/internal/health"
	"github.com/wishlist/identity/internal/httpapi"
	"github.com/wishlist/identity/internal/idempotency"
	"github.com/wishlist/identity/internal/jwt"
	"github.com/wishlist/identity/internal/obs"
	"github.com/wishlist/identity/internal/ratelimit"
	appoutbox "github.com/wishlist/identity/internal/outbox"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server exited with error", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger, shutdownObs, err := obs.Init(ctx, obs.Config{
		Service:      cfg.Service,
		Version:      cfg.Version,
		Env:          cfg.Env,
		Level:        cfg.LogLevel,
		OTLPEndpoint: cfg.OTLP.Endpoint,
		OTLPInsecure: cfg.OTLP.Insecure,
		SampleRatio:  cfg.OTLP.Ratio,
	})
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownObs(ctx)
	}()

	db, err := postgres.Open(ctx, cfg.Postgres)
	if err != nil {
		return err
	}
	defer db.Close()

	rd, err := redisadapter.Open(ctx, cfg.Redis.URL)
	if err != nil {
		return err
	}
	defer rd.Close()

	repo := postgres.NewRepository(db)
	jwtSvc := &jwt.Service{Keys: &jwt.PostgresKeyStore{DB: db}, Issuer: cfg.Issuer}

	// Bootstrap the JWT key on first start.
	if err := jwtSvc.BootstrapKey(ctx); err != nil {
		return err
	}

	authSvc := &app.AuthService{
		Users:            repo,
		Sessions:         repo,
		PasswordResets:   repo,
		JWT:              jwtSvc,
		Now:              time.Now,
		SessionTTL:       cfg.SessionTTL,
		PasswordResetTTL: cfg.PasswordResetTTL,
	}
	userSvc := &app.UserService{
		Users:  repo,
		JWT:    jwtSvc,
		Now:    time.Now,
		JWTTTL: 5 * time.Minute,
	}

	// Health checks.
	healthHandler := httpapi.NewLiveHealthHandler()
	healthHandler.SetReady(buildReadyCheck(ctx, db, rd, jwtSvc))
	healthHandler.SetStarted(buildStartupCheck(ctx, db, repo))

	// Rate limit + idempotency.
	limiter := ratelimit.New(rd, cfg.LoginRateLimitMax, cfg.LoginRateLimitWindow)
	idem := idempotency.New(24 * time.Hour)

	// Handlers.
	authHandler := &httpapi.AuthHandler{
		Auth:       authSvc,
		UserSvc:    userSvc,
		JWT:        jwtSvc,
		Idem:       idem,
		JWTTTL:     5 * time.Minute,
		SessionTTL: cfg.SessionTTL,
		// Limiter is wired here so POST /v1/auth/login hits the
		// rate-limit check BEFORE the argon2 verify per ADR 0004.
		Limiter: limiter,
	}

	// Cookie session resolver. Shared by UserHandler.Me and
	// AuthHandler.Logout — the resolver enforces CSRF on non-GET
	// verbs, so /v1/auth/logout goes through it too (see the
	// logout handler for the failure-mode table).
	resolver := httpapi.NewCookieSessionResolver(repo, time.Now)
	authHandler.Resolver = resolver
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

	// JWT middleware for /internal/*.
	// The middleware expects the audience to match the service name.
	// The handler decides whether to gate by audience (e.g. contact).
	jwtMW := httpapi.NewJWTMiddleware(jwtSvc, cfg.InternalAudience)

	router := httpapi.NewRouter(httpapi.RouterConfig{
		Logger:          logger,
		HealthHandler:   healthHandler,
		AuthHandler:     authHandler,
		UserHandler:     userHandler,
		InternalHandler: internalHandler,
		JWTInternal:     jwtMW,
	})

	// Wrap the router with otelhttp.
	wrapped := obs.WrapHTTPHandler(router, cfg.Service)

	srv := &http.Server{
		Addr:              cfg.HTTPListen,
		Handler:           wrapped,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Optional: relay + broker (deployed as a separate deployment unit
	// in the slice-1 model; co-located here for the single-pod dev
	// environment).
	relayCtx, cancelRelay := context.WithCancel(ctx)
	defer cancelRelay()
	_ = runRelayOrSentinel(relayCtx, cfg, repo, logger)

	// Run the server.
	go func() {
		logger.Info("server listening", slog.String("addr", cfg.HTTPListen))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("listen failed", slog.Any("error", err))
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("graceful shutdown starting")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("server shutdown", slog.Any("error", err))
	}
	cancelRelay()
	// In-process rate limiter reference kept reachable for linker
	// analysis; the actual limiter is invoked inside the handler.
	_ = limiter
	return nil
}

// runRelayOrSentinel starts the outbox relay in-process; when the
// broker is unreachable, it returns with a warning rather than
// crashing the HTTP server. Slice 1 ships the relay in the same
// process as the HTTP server so a single-pod dev environment can
// run without a sidecar.
func runRelayOrSentinel(ctx context.Context, cfg *config.Config, repo *postgres.Repository, logger *obs.Logger) error {
	pub := broker.New(cfg.Kafka.Brokers, cfg.Kafka.Topic, cfg.Kafka.BatchSize, cfg.Kafka.BatchInterval)
	defer pub.Close()
	relay := &appoutbox.Relay{
		Repo:      repo,
		Publisher: pub,
		Log:       logger,
		BatchSize: cfg.Kafka.BatchSize,
		Now:       time.Now,
	}
	if err := relay.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Warn("relay stopped", slog.Any("error", err))
	}
	return nil
}

// buildReadyCheck returns a closure that runs the readiness checks.
func buildReadyCheck(ctx context.Context, db *sql.DB, rd *redis.Client, jwtSvc *jwt.Service) func(context.Context) health.Result {
	return func(ctx context.Context) health.Result {
		checks := []health.Check{
			health.Func{N: "postgres", F: func(ctx context.Context) error {
				return db.PingContext(ctx)
			}},
			health.Func{N: "redis", F: func(ctx context.Context) error {
				return rd.Ping(ctx).Err()
			}},
			health.Func{N: "jwks", F: func(ctx context.Context) error {
				_, err := jwtSvc.ActivePublicKeys(ctx)
				return err
			}},
		}
		return health.RunAll(ctx, checks, time.Now())
	}
}

// buildStartupCheck returns a closure that runs the startup checks.
func buildStartupCheck(ctx context.Context, db *sql.DB, repo *postgres.Repository) func(context.Context) health.Result {
	return func(ctx context.Context) health.Result {
		checks := []health.Check{
			health.Func{N: "db_schema", F: func(ctx context.Context) error {
				// The presence of the users table is the
				// contract that migrations have run.
				_, err := db.ExecContext(ctx, "SELECT 1 FROM users LIMIT 0")
				return err
			}},
			health.Func{N: "outbox_warm", F: func(ctx context.Context) error {
				_, err := repo.PendingCount(ctx)
				return err
			}},
		}
		return health.RunAll(ctx, checks, time.Now())
	}
}
