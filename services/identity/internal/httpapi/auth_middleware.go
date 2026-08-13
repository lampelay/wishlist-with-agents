// Package httpapi — auth middleware.
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/domain/apperrors"
	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/domain/session"
	"github.com/wishlist/identity/internal/jwt"
)

// cookieSessionResolver resolves the session from the
// `__Host-session` cookie. It enforces the CSRF token on
// non-GET requests.
type cookieSessionResolver struct {
	Sessions SessionResolverRepo
	Now      func() time.Time
}

// SessionResolverRepo is the slice the resolver needs from the
// session repository.
type SessionResolverRepo interface {
	FindSessionByID(ctx context.Context, id identifier.SessionID) (*session.Session, error)
}

// NewCookieSessionResolver returns the standard resolver.
func NewCookieSessionResolver(sessions SessionResolverRepo, now func() time.Time) *cookieSessionResolver {
	if now == nil {
		now = time.Now
	}
	return &cookieSessionResolver{Sessions: sessions, Now: now}
}

// Resolve returns the user id AND the session id behind the cookie.
// The session id is exposed alongside the user id so handlers that
// need to revoke the session (e.g. /v1/auth/logout) can do so without
// re-reading the cookie and bypassing the CSRF check.
func (r *cookieSessionResolver) Resolve(req *http.Request) (identifier.UserID, identifier.SessionID, error) {
	cookie, err := req.Cookie(SessionCookieName)
	if err != nil {
		return "", "", apperrors.New(apperrors.KindUnauthorized, "no_session", "Session cookie is missing")
	}
	sid, err := identifier.ParseSessionID(cookie.Value)
	if err != nil {
		return "", "", apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid")
	}
	sess, err := r.Sessions.FindSessionByID(req.Context(), sid)
	if err != nil {
		return "", "", apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid")
	}
	if !sess.IsActive(r.Now().UTC()) {
		return "", "", apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid")
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		csrf := ReadCSRFToken(req)
		if !sess.CheckCSRF(csrf) {
			return "", "", apperrors.New(apperrors.KindForbidden, "csrf_invalid", "CSRF token missing or invalid")
		}
	}
	return sess.UserID(), sid, nil
}

// JWTContext is the data extracted from a successfully verified JWT.
type JWTContext struct {
	Subject  identifier.UserID
	Audience string
	Issuer   string
}

// jwtMiddleware verifies the Authorization: Bearer header. It is
// applied to the /internal/* endpoints.
type jwtMiddleware struct {
	Verifier         jwt.Verifier
	ExpectedAudience string
}

// NewJWTMiddleware returns a middleware that verifies the JWT and
// expects the given audience.
func NewJWTMiddleware(v jwt.Verifier, expectedAudience string) *jwtMiddleware {
	return &jwtMiddleware{Verifier: v, ExpectedAudience: expectedAudience}
}

// Middleware returns the wrapped handler. The handler is invoked
// only when the JWT is valid and the audience matches.
func (m *jwtMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindUnauthorized, "missing_bearer", "Authorization: Bearer <token> required"))
			return
		}
		raw := strings.TrimPrefix(auth, "Bearer ")
		claims, err := m.Verifier.Verify(r.Context(), raw, m.ExpectedAudience)
		if err != nil {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindUnauthorized, "invalid_token", "Token is invalid or expired"))
			return
		}
		uid, err := identifier.ParseUserID(claims.Subject)
		if err != nil {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindUnauthorized, "invalid_token", "Token subject is invalid"))
			return
		}
		ctx := context.WithValue(r.Context(), jwtContextKey{}, &JWTContext{
			Subject:  uid,
			Audience: claims.Audience,
			Issuer:   claims.Issuer,
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// JWTContextFrom returns the JWT context attached to the request, or nil.
func JWTContextFrom(ctx context.Context) *JWTContext {
	v, _ := ctx.Value(jwtContextKey{}).(*JWTContext)
	return v
}

// jwtContextKey is the unexported context key.
type jwtContextKey struct{}
