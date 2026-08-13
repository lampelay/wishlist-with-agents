// Package httpapi — router.
package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/wishlist/identity/internal/health"
	"github.com/wishlist/identity/internal/obs"
)

// RouterConfig bundles the deps for the router.
type RouterConfig struct {
	Logger        *obs.Logger
	HealthHandler *HealthHandler
	AuthHandler   *AuthHandler
	UserHandler   *UserHandler
	InternalHandler *InternalHandler
	JWTInternal   *jwtMiddleware // middleware for /internal/*
}

// NewRouter builds the http.Handler.
func NewRouter(cfg RouterConfig) http.Handler {
	mux := http.NewServeMux()

	// Health endpoints.
	mux.HandleFunc("/healthz", cfg.HealthHandler.Live)
	mux.HandleFunc("/readyz", cfg.HealthHandler.Ready)
	mux.HandleFunc("/startupz", cfg.HealthHandler.Startup)

	// Metrics endpoint.
	mux.Handle("/metrics", promhttp.Handler())

	// BFF-mediated auth endpoints. These are intentionally NOT
	// protected by JWTInternal: they are invoked by the BFF, which
	// authenticates with the cookie session + X-Forwarded-Service
	// header, not with a service-to-service JWT.
	mux.HandleFunc("/v1/auth/register", cfg.AuthHandler.Register)
	mux.HandleFunc("/v1/auth/login", cfg.AuthHandler.Login)
	mux.HandleFunc("/v1/auth/logout", cfg.AuthHandler.Logout)
	mux.HandleFunc("/v1/auth/password-reset/request", cfg.AuthHandler.PasswordResetRequest)
	mux.HandleFunc("/v1/auth/password-reset/confirm", cfg.AuthHandler.PasswordResetConfirm)

	// v1/users/me — cookie session (no JWT).
	mux.HandleFunc("/v1/users/me", cfg.UserHandler.Me)

	// Internal endpoints. Wrapped with JWTInternal so the JWT check
	// is applied ONLY on this tree — the public mux never sees an
	// Authorization: Bearer header.
	internalMux := http.NewServeMux()
	// /internal/jwks.json is intentionally unauthenticated per the
	// contract (openAPI declares security: []) — JWKS consumers
	// fetch public keys without presenting credentials. The
	// per-path skip below in internalJWTMiddleware handles this.
	internalMux.HandleFunc("/internal/jwks.json", cfg.InternalHandler.JWKS)
	internalMux.HandleFunc("/internal/users/", func(w http.ResponseWriter, r *http.Request) {
		// /internal/users/{id} or /internal/users/{id}/contact
		path := r.URL.Path
		switch {
		case endsWith(path, "/contact"):
			// Extract userId.
			uid := path[len("/internal/users/") : len(path)-len("/contact")]
			ctx := JWTContextFrom(r.Context())
			aud := ""
			if ctx != nil {
				aud = ctx.Audience
			}
			cfg.InternalHandler.GetUserContact(w, r, uid, aud)
		default:
			uid := path[len("/internal/users/"):]
			cfg.InternalHandler.GetUserByID(w, r, uid)
		}
	})
	internalMux.HandleFunc("/internal/sessions/validate", cfg.UserHandler.ValidateSession)

	// Apply JWT auth only to the /internal/* subtree (minus /internal/jwks.json,
	// which is unauthenticated per the contract). Public endpoints such
	// as /v1/auth/login MUST remain reachable without an Authorization
	// header; JWTInternal is applied to internalMux separately so the
	// root mux never carries the JWT check.
	protectedInternal := internalJWTMiddleware(cfg.JWTInternal, "/internal/jwks.json")(internalMux)

	// Mount the protected internal subtree under the root mux so the
	// rest of the middleware chain (Recovery, RequestLogger, JSONParser)
	// still applies uniformly.
	mux.Handle("/internal/", protectedInternal)

	// Wrap the mux with middleware.
	var h http.Handler = mux
	h = JSONParser(h)
	h = Recovery(cfg.Logger)(h)
	h = RequestLogger(cfg.Logger)(h)
	return h
}

// internalJWTMiddleware applies jwtMW to all paths EXCEPT those whose
// URL starts with any prefix in skip. The contract declares
// /internal/jwks.json unauthenticated; without this carve-out,
// downstream services would need to send an Authorization header to
// fetch public keys — which is not how JWKS works. Other /internal/*
// endpoints remain JWT-protected.
func internalJWTMiddleware(jwtMW *jwtMiddleware, skip ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, prefix := range skip {
				if strings.HasPrefix(r.URL.Path, prefix) {
					next.ServeHTTP(w, r)
					return
				}
			}
			jwtMW.Middleware(next).ServeHTTP(w, r)
		})
	}
}

// endsWith is a small helper to keep the file free of strings imports.
func endsWith(s, suffix string) bool {
	if len(suffix) > len(s) {
		return false
	}
	return s[len(s)-len(suffix):] == suffix
}

// NewLiveHealthHandler returns a minimal health handler that always
// returns 200. Useful for tests.
func NewLiveHealthHandler() *HealthHandler {
	return &HealthHandler{StartedAt: time.Now()}
}

// SetReady hooks the readiness check.
func (h *HealthHandler) SetReady(fn func(context.Context) health.Result) {
	h.ReadyFn = fn
}

// SetStarted hooks the startup check.
func (h *HealthHandler) SetStarted(fn func(context.Context) health.Result) {
	h.StartedFn = fn
}

// WriteString is a small helper used by health handlers.
func WriteString(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// WriteInt writes a status code without a body.
func WriteInt(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
}

// StatusToInt is a tiny helper around the strconv import.
func StatusToInt(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
