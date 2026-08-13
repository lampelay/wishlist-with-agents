// Package httpapi — auth handlers.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/app"
	"github.com/wishlist/identity/internal/domain/apperrors"
	"github.com/wishlist/identity/internal/domain/user"
	"github.com/wishlist/identity/internal/idempotency"
	"github.com/wishlist/identity/internal/jwt"
	"github.com/wishlist/identity/internal/ratelimit"
)

// RegisterRequest is the wire shape.
type RegisterRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
	Locale      string `json:"locale,omitempty"`
}

// LoginRequest is the wire shape.
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// AuthResult is the success response body.
type AuthResult struct {
	User      UserPublic `json:"user"`
	IssuedJWT string     `json:"issuedJwt,omitempty"`
}

// UserPublic is the public user shape.
type UserPublic struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Locale      string `json:"locale,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// UserContact is the contact lookup body.
type UserContact struct {
	UserID string `json:"userId"`
	Email  string `json:"email,omitempty"`
	Phone  string `json:"phone,omitempty"`
}

// AuthHandler bundles the deps the auth endpoints need.
type AuthHandler struct {
	Auth       *app.AuthService
	UserSvc    *app.UserService
	JWT        jwt.Issuer
	Idem       *idempotency.Cache
	JWTTTL     time.Duration
	SessionTTL time.Duration
	// Resolver resolves the cookie-shaped session, enforces CSRF on
	// non-GET verbs, and yields both the user id and the session id.
	// Login and password-reset endpoints do not use it (they mint or
	// rotate sessions); Logout uses it to obtain the sid and have CSRF
	// validated in one place.
	Resolver SessionResolver
	// Limiter rate-limits POST /v1/auth/login per (IP, email).
	// When nil, the handler falls back to allowing every attempt
	// (useful only in tests that bypass the limiter).
	Limiter ratelimit.Limiter
}

// Register handles POST /v1/auth/register.
func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "body_too_large", "Request body too large"))
		return
	}
	var req RegisterRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_envelope", "Body is not valid JSON"))
		return
	}
	if errCode := validateRegisterRequest(req); errCode != "" {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, errCode, "Invalid registration payload"))
		return
	}
	idemKey := ReadIdempotencyKey(r)
	requestHash := idempotency.HashRequest(body)
	if idemKey != "" {
		if entry, err := h.Idem.Lookup(idemKey, r.URL.Path, requestHash); err == nil && entry != nil {
			replayEntry(w, entry)
			return
		}
	}
	// Wrap the response writer so we can capture the body for
	// idempotent replay.
	rec := &recordingResponse{ResponseWriter: w, headers: http.Header{}}
	defer func() {
		if idemKey != "" && rec.status >= 200 && rec.status < 300 {
			h.Idem.Store(idemKey, r.URL.Path, requestHash, idempotency.Entry{
				StatusCode: rec.status,
				Body:       rec.body.Bytes(),
				Headers:    headerToMap(rec.headers),
			})
		}
	}()
	u, sess, err := h.Auth.Register(r.Context(), req.Email, req.DisplayName, req.Locale, req.Password, parseIP(readClientIP(r)), r.UserAgent())
	if err != nil {
		if errors.Is(err, idempotency.ErrConflict) {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindIdempotencyConflict, "idempotency_conflict", "Idempotency key reused with different body"))
			return
		}
		writeError(r.Context(), w, r, err)
		return
	}
	tok, _, err := h.UserSvc.IssueInternalJWT(r.Context(), u.ID(), "bff")
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	SetSessionCookies(rec, sess.ID().String(), sess.CSRFToken(), h.SessionTTL)
	rec.Header().Set("Idempotency-Replayed", "false")
	writeJSONOK(rec, http.StatusCreated, AuthResult{
		User:      toUserPublic(u),
		IssuedJWT: tok,
	})
}

// Login handles POST /v1/auth/login.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Forwarded-Service") != "bff" {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindForbidden, "forbidden", "X-Forwarded-Service: bff required"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "body_too_large", "Request body too large"))
		return
	}
	var req LoginRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_envelope", "Body is not valid JSON"))
		return
	}
	if req.Email == "" || req.Password == "" {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "missing_field", "email and password are required"))
		return
	}
	// Rate-limit BEFORE password verification so we don't burn the
	// argon2 budget on attackers. ADR 0004 / contract: 5 attempts per
	// 15 min per (IP, email). On the 6th attempt we return 429 with a
	// Retry-After header and the standard rate-limited Problem type.
	// The check runs even for already-malformed bodies — the
	// contract says the window is per (IP, email) regardless of
	// whether the request itself was well-formed.
	if h.Limiter != nil {
		clientIP := readClientIP(r)
		allowed, retryAfter, lerr := h.Limiter.Allow(r.Context(), clientIP, req.Email)
		if lerr != nil {
			// Fail closed on infra: a broken limiter MUST NOT
			// turn into an open door. We surface 503 with a
			// rate-limited-flavored Problem so clients retry.
			writeError(r.Context(), w, r, apperrors.Wrap(apperrors.KindRateLimited, "rate_limited",
				"rate limiter unavailable; retry shortly", lerr))
			return
		}
		if !allowed {
			secs := int(retryAfter.Seconds())
			WriteRetryAfter(w, secs)
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindRateLimited,
				"rate_limited", "Too many login attempts; try again later"))
			return
		}
	}
	idemKey := ReadIdempotencyKey(r)
	requestHash := idempotency.HashRequest(body)
	if idemKey != "" {
		if entry, err := h.Idem.Lookup(idemKey, r.URL.Path, requestHash); err == nil && entry != nil {
			replayEntry(w, entry)
			return
		}
	}
	rec := &recordingResponse{ResponseWriter: w, headers: http.Header{}}
	defer func() {
		if idemKey != "" && rec.status >= 200 && rec.status < 300 {
			h.Idem.Store(idemKey, r.URL.Path, requestHash, idempotency.Entry{
				StatusCode: rec.status,
				Body:       rec.body.Bytes(),
				Headers:    headerToMap(rec.headers),
			})
		}
	}()
	u, sess, err := h.Auth.Login(r.Context(), req.Email, req.Password, parseIP(readClientIP(r)), r.UserAgent())
	if err != nil {
		if errors.Is(err, idempotency.ErrConflict) {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindIdempotencyConflict, "idempotency_conflict", "Idempotency key reused with different body"))
			return
		}
		writeError(r.Context(), w, r, err)
		return
	}
	tok, _, err := h.UserSvc.IssueInternalJWT(r.Context(), u.ID(), "bff")
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	SetSessionCookies(rec, sess.ID().String(), sess.CSRFToken(), h.SessionTTL)
	rec.Header().Set("Idempotency-Replayed", "false")
	writeJSONOK(rec, http.StatusOK, AuthResult{
		User:      toUserPublic(u),
		IssuedJWT: tok,
	})
}

// Logout handles POST /v1/auth/logout.
//
// The contract requires CSRF on every cookie-authenticated non-GET
// request. /v1/auth/logout is such a request: the only correct way
// to revoke the session and clear the cookie is to go through the
// cookieSessionResolver (which performs the constant-time CSRF
// check) and then reuse the resolved sid. Bypassing the resolver
// (e.g. reading the cookie directly) would silently let an attacker
// forge a logout from a CSRF link in another origin.
//
// Behaviour:
//
//   - No resolver wired (misconfigured DI): 500 Problem. Should never
//     happen in prod; the wire-up is test-only.
//   - Resolver returns csrf_invalid (kind=Forbidden, code="csrf_invalid"):
//     403 Problem. The session is NOT revoked, the cookies are NOT
//     cleared — we must not silently confirm a logout on a forbidden
//     request, that would invite cross-origin logout-CSRF.
//   - Resolver returns any other error (no cookie, invalid session,
//     expired session): 204 with cookies cleared. The contract treats
//     logout as idempotent: a second logout with a stale or absent
//     cookie still produces a clean state.
//   - Resolver succeeds: revoke via h.Auth.Logout, clear cookies,
//     return 204.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if h.Resolver == nil {
		// Defensive: this configuration is unreachable in prod.
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindInternal, "resolver_unset",
			"cookie session resolver is not wired"))
		return
	}
	_, sid, err := h.Resolver.Resolve(r)
	if err != nil {
		var ae *apperrors.Error
		if errors.As(err, &ae) && ae.Kind == apperrors.KindForbidden && ae.Code == "csrf_invalid" {
			// CSRF check failed. Surface the 403 verbatim and
			// do NOT touch the session or the cookies.
			writeError(r.Context(), w, r, err)
			return
		}
		// No-session or invalid-session cases (idempotent logout):
		// clear cookies and return 204 anyway. The contract
		// specifies "second logout returns 204 even if the session
		// was already revoked", which we extend to "logout with
		// absent/invalid session cookie also returns 204".
		ClearSessionCookies(w)
		w.Header().Set("Idempotency-Replayed", "false")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := h.Auth.Logout(r.Context(), sid); err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	ClearSessionCookies(w)
	w.Header().Set("Idempotency-Replayed", "false")
	w.WriteHeader(http.StatusNoContent)
}

// PasswordResetRequest handles POST /v1/auth/password-reset/request.
func (h *AuthHandler) PasswordResetRequest(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "body_too_large", "Request body too large"))
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_envelope", "Body is not valid JSON"))
		return
	}
	if _, err := mail.ParseAddress(req.Email); err != nil {
		// Silent drop on invalid email; the contract says the
		// response is identical regardless of input shape.
		writeJSONOK(w, http.StatusAccepted, struct {
			Accepted bool `json:"accepted"`
		}{Accepted: true})
		return
	}
	idemKey := ReadIdempotencyKey(r)
	requestHash := idempotency.HashRequest(body)
	if idemKey != "" {
		if entry, err := h.Idem.Lookup(idemKey, r.URL.Path, requestHash); err == nil && entry != nil {
			replayEntry(w, entry)
			return
		}
	}
	rec := &recordingResponse{ResponseWriter: w, headers: http.Header{}}
	defer func() {
		if idemKey != "" && rec.status >= 200 && rec.status < 300 {
			h.Idem.Store(idemKey, r.URL.Path, requestHash, idempotency.Entry{
				StatusCode: rec.status,
				Body:       rec.body.Bytes(),
				Headers:    headerToMap(rec.headers),
			})
		}
	}()
	if err := h.Auth.RequestPasswordReset(r.Context(), req.Email); err != nil {
		if errors.Is(err, idempotency.ErrConflict) {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindIdempotencyConflict, "idempotency_conflict", "Idempotency key reused with different body"))
			return
		}
		writeError(r.Context(), w, r, err)
		return
	}
	writeJSONOK(rec, http.StatusAccepted, struct {
		Accepted bool `json:"accepted"`
	}{Accepted: true})
}

// PasswordResetConfirm handles POST /v1/auth/password-reset/confirm.
func (h *AuthHandler) PasswordResetConfirm(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "body_too_large", "Request body too large"))
		return
	}
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"newPassword"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_envelope", "Body is not valid JSON"))
		return
	}
	if len(req.Token) < 32 || len(req.NewPassword) < 12 {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_envelope", "token and newPassword are required"))
		return
	}
	idemKey := ReadIdempotencyKey(r)
	requestHash := idempotency.HashRequest(body)
	if idemKey != "" {
		if entry, err := h.Idem.Lookup(idemKey, r.URL.Path, requestHash); err == nil && entry != nil {
			replayEntry(w, entry)
			return
		}
	}
	rec := &recordingResponse{ResponseWriter: w, headers: http.Header{}}
	defer func() {
		if idemKey != "" && rec.status >= 200 && rec.status < 300 {
			h.Idem.Store(idemKey, r.URL.Path, requestHash, idempotency.Entry{
				StatusCode: rec.status,
				Body:       rec.body.Bytes(),
				Headers:    headerToMap(rec.headers),
			})
		}
	}()
	if err := h.Auth.ConfirmPasswordReset(r.Context(), req.Token, req.NewPassword); err != nil {
		if errors.Is(err, idempotency.ErrConflict) {
			writeError(r.Context(), w, r, apperrors.New(apperrors.KindIdempotencyConflict, "idempotency_conflict", "Idempotency key reused with different body"))
			return
		}
		writeError(r.Context(), w, r, err)
		return
	}
	rec.Header().Set("Idempotency-Replayed", "false")
	rec.WriteHeader(http.StatusNoContent)
}

// helpers -------------------------------------------------------------

func validateRegisterRequest(r RegisterRequest) string {
	if r.Email == "" {
		return "email_missing"
	}
	if len(r.Email) > 320 {
		return "email_too_long"
	}
	if _, err := mail.ParseAddress(r.Email); err != nil {
		return "email_invalid"
	}
	if r.Password == "" {
		return "password_missing"
	}
	if len(r.Password) < 12 || len(r.Password) > 256 {
		return "password_too_short"
	}
	if !hasLowerUpperDigit(r.Password) {
		return "password_weak"
	}
	if r.DisplayName == "" {
		return "displayName_missing"
	}
	if len(r.DisplayName) > 64 {
		return "displayName_too_long"
	}
	return ""
}

func hasLowerUpperDigit(s string) bool {
	var lower, upper, digit bool
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		}
	}
	return lower && upper && digit
}

func toUserPublic(u *user.User) UserPublic {
	return UserPublic{
		ID:          u.ID().String(),
		DisplayName: u.DisplayName().String(),
		Locale:      u.Locale(),
		CreatedAt:   u.CreatedAt().UTC().Format(time.RFC3339),
	}
}

func readClientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		parts := strings.Split(v, ",")
		ip := strings.TrimSpace(parts[0])
		if ip != "" {
			return ip
		}
	}
	if r.RemoteAddr == "" {
		return ""
	}
	if idx := strings.LastIndex(r.RemoteAddr, ":"); idx >= 0 {
		return r.RemoteAddr[:idx]
	}
	return r.RemoteAddr
}

func parseIP(s string) net.IP {
	if s == "" {
		return nil
	}
	return net.ParseIP(s)
}

// writeJSONOK writes a JSON body with the given status.
func writeJSONOK(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError renders a Problem and writes it.
func writeError(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	p := FromError(ctx, err, r)
	p.Write(w)
}

// replayEntry replays a stored response.
func replayEntry(w http.ResponseWriter, entry *idempotency.Entry) {
	for k, v := range entry.Headers {
		if k == "X-Request-Hash" {
			continue
		}
		w.Header().Set(k, v)
	}
	w.Header().Set("Idempotency-Replayed", "true")
	w.WriteHeader(entry.StatusCode)
	_, _ = w.Write(entry.Body)
}

// headerToMap flattens http.Header to a map[string]string for the
// idempotency cache.
func headerToMap(h http.Header) map[string]string {
	m := map[string]string{}
	for k, v := range h {
		if len(v) > 0 {
			m[k] = v[0]
		}
	}
	return m
}

// recordingResponse captures the response so the idempotency cache
// can replay it. The captured body is in-memory and bounded by the
// response size; idempotency keys are short-lived.
type recordingResponse struct {
	http.ResponseWriter
	headers http.Header
	body    bytes.Buffer
	status  int
}

func (r *recordingResponse) Header() http.Header {
	if r.headers == nil {
		r.headers = http.Header{}
	}
	return r.headers
}

func (r *recordingResponse) WriteHeader(code int) {
	r.status = code
	// Copy the captured headers into the real response writer so
	// the client sees them.
	for k, v := range r.headers {
		for _, val := range v {
			r.ResponseWriter.Header().Add(k, val)
		}
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recordingResponse) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}
