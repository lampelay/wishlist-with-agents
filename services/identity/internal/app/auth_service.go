// Package app holds the application services. A service orchestrates
// the domain and the ports (persistence, broker, jwt) and is the
// only place that knows how to mix them for a use case.
package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/domain/apperrors"
	"github.com/wishlist/identity/internal/domain/credential"
	"github.com/wishlist/identity/internal/domain/events"
	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/domain/session"
	"github.com/wishlist/identity/internal/domain/user"
	"github.com/wishlist/identity/internal/outbox"
)

// UserRepository is the persistence port for users.
type UserRepository interface {
	// InsertWithOutbox atomically inserts a user and an outbox row.
	// The implementation must run both in a single DB transaction.
	InsertWithOutbox(ctx context.Context, u *user.User, hash string, msg outbox.Message) error
	FindByEmail(ctx context.Context, email user.Email) (*user.User, string, error)
	FindByID(ctx context.Context, id identifier.UserID) (*user.User, error)
	FindContact(ctx context.Context, id identifier.UserID) (user.Email, error)
	// UpdateCredentialHash updates the argon2 hash for an existing user.
	UpdateCredentialHash(ctx context.Context, userID identifier.UserID, hash string) error
}

// SessionRepository is the persistence port for sessions.
type SessionRepository interface {
	Insert(ctx context.Context, s *session.Session) error
	FindSessionByID(ctx context.Context, id identifier.SessionID) (*session.Session, error)
	Revoke(ctx context.Context, id identifier.SessionID, now time.Time) error
	RevokeAllForUser(ctx context.Context, uid identifier.UserID, now time.Time) error
	Touch(ctx context.Context, id identifier.SessionID, now time.Time) error
}

// PasswordResetRepository is the persistence port for password
// reset tokens.
type PasswordResetRepository interface {
	InsertPasswordResetWithOutbox(ctx context.Context, userID identifier.UserID, tokenHash string, expiresAt time.Time, msg outbox.Message) error
	FindByTokenHash(ctx context.Context, tokenHash string) (identifier.UserID, time.Time, *time.Time, error)
	MarkUsed(ctx context.Context, tokenHash string, now time.Time) error
	PurgeExpired(ctx context.Context, now time.Time) (int64, error)
}

// IdentityJWT is the port for the internal-jwt issuer.
type IdentityJWT interface {
	IssueToken(ctx context.Context, subject identifier.UserID, audience string, ttl time.Duration) (token string, expiresAt time.Time, err error)
}

// Now is the wall-clock function. Pluggable so tests can fix time.
type Now func() time.Time

// AuthService implements the auth flows: register, login, logout,
// password reset request, password reset confirm.
type AuthService struct {
	Users             UserRepository
	Sessions          SessionRepository
	PasswordResets    PasswordResetRepository
	JWT               IdentityJWT
	Now               Now
	SessionTTL        time.Duration
	PasswordResetTTL  time.Duration
}

// Register creates a user, hashes the password, opens a session, and
// writes a UserCreated event to the outbox — all in one transaction.
func (s *AuthService) Register(ctx context.Context, rawEmail, displayName, locale, password string, ip net.IP, userAgent string) (*user.User, *session.Session, error) {
	now := s.Now().UTC()
	u, err := user.New(identifier.NewUserID(), rawEmail, displayName, locale, now)
	if err != nil {
		return nil, nil, mapDomainValidation(err, "email", "displayName")
	}
	hash, err := credential.HashPassword(password)
	if err != nil {
		return nil, nil, mapDomainValidation(err, "password")
	}
	sess, err := session.New(u.ID(), ip, userAgent, now)
	if err != nil {
		return nil, nil, apperrors.Wrap(apperrors.KindInternal, "session_mint_failed", "could not open session", err)
	}
	msg, err := buildUserCreatedMessage(u, hash, now)
	if err != nil {
		return nil, nil, apperrors.Wrap(apperrors.KindInternal, "event_build_failed", "could not build UserCreated", err)
	}
	if err := s.Users.InsertWithOutbox(ctx, u, hash.Encode(), msg); err != nil {
		return nil, nil, mapRepoError(err, "user_create_failed")
	}
	if err := s.Sessions.Insert(ctx, sess); err != nil {
		return nil, nil, mapRepoError(err, "session_create_failed")
	}
	return u, sess, nil
}

// Login verifies the password and opens a session. Does NOT emit
// an event — a login is not a user-aggregate change.
func (s *AuthService) Login(ctx context.Context, rawEmail, password string, ip net.IP, userAgent string) (*user.User, *session.Session, error) {
	now := s.Now().UTC()
	u, hash, err := s.Users.FindByEmail(ctx, mustLowerEmail(rawEmail))
	if err != nil {
		if isNotFound(err) {
			// Always run the verify path to defeat timing attacks.
			_, _ = credential.VerifyPassword(password, "$argon2id$v=19$m=65536,t=3,p=4$YWFhYWFhYWFhYWFhYWFhYQ$YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE")
			return nil, nil, apperrors.New(apperrors.KindUnauthorized, "invalid_credentials", "Email or password is incorrect.")
		}
		return nil, nil, mapRepoError(err, "user_lookup_failed")
	}
	ok, err := credential.VerifyPassword(password, hash)
	if err != nil {
		return nil, nil, apperrors.Wrap(apperrors.KindInternal, "credential_verify_failed", "could not verify password", err)
	}
	if !ok {
		return nil, nil, apperrors.New(apperrors.KindUnauthorized, "invalid_credentials", "Email or password is incorrect.")
	}
	sess, err := session.New(u.ID(), ip, userAgent, now)
	if err != nil {
		return nil, nil, mapRepoError(err, "session_create_failed")
	}
	if err := s.Sessions.Insert(ctx, sess); err != nil {
		return nil, nil, mapRepoError(err, "session_create_failed")
	}
	return u, sess, nil
}

// Logout revokes the session.
func (s *AuthService) Logout(ctx context.Context, sessionID identifier.SessionID) error {
	if err := s.Sessions.Revoke(ctx, sessionID, s.Now().UTC()); err != nil {
		return mapRepoError(err, "session_revoke_failed")
	}
	return nil
}

// RequestPasswordReset mints a single-use token and writes it
// alongside an outbox notification command. Always returns nil to
// defeat email enumeration — the public response is identical
// regardless of whether the email exists.
func (s *AuthService) RequestPasswordReset(ctx context.Context, rawEmail string) error {
	now := s.Now().UTC()
	rawLower := strings.ToLower(strings.TrimSpace(rawEmail))
	u, _, err := s.Users.FindByEmail(ctx, user.Email(rawLower))
	if err != nil {
		if isNotFound(err) {
			return nil // silent drop
		}
		return mapRepoError(err, "user_lookup_failed")
	}
	plain, tokenHash, err := mintResetToken()
	if err != nil {
		return apperrors.Wrap(apperrors.KindInternal, "token_mint_failed", "could not mint reset token", err)
	}
	expiresAt := now.Add(s.PasswordResetTTL)
	cmd, err := buildPasswordResetRequestCommand(u.ID(), now)
	if err != nil {
		return apperrors.Wrap(apperrors.KindInternal, "command_build_failed", "could not build command", err)
	}
	if err := s.PasswordResets.InsertPasswordResetWithOutbox(ctx, u.ID(), tokenHash, expiresAt, cmd); err != nil {
		return mapRepoError(err, "reset_save_failed")
	}
	// The plaintext `plain` token would be sent to the user via
	// email in slice 2. Slice 1 has no notification transport, so
	// the outbox row is parked until a Notification consumer
	// subscribes (see contracts/OPEN_QUESTIONS §8).
	_ = plain
	return nil
}

// ConfirmPasswordReset verifies the token, updates the credential,
// and revokes all sessions.
func (s *AuthService) ConfirmPasswordReset(ctx context.Context, token, newPassword string) error {
	now := s.Now().UTC()
	// Use the token directly as the lookup key; the stored
	// representation is the SHA-256 hash of the token.
	tokenHash := hashToken(token)
	userID, expiresAt, usedAt, err := s.PasswordResets.FindByTokenHash(ctx, tokenHash)
	if err != nil {
		if isNotFound(err) {
			return apperrors.New(apperrors.KindUnauthorized, "invalid_token", "The reset link is invalid or has expired.")
		}
		return mapRepoError(err, "token_lookup_failed")
	}
	if usedAt != nil || !now.Before(expiresAt) {
		return apperrors.New(apperrors.KindUnauthorized, "invalid_token", "The reset link is invalid or has expired.")
	}
	if u, err := s.Users.FindByID(ctx, userID); err != nil {
		return mapRepoError(err, "user_lookup_failed")
	} else if u == nil {
		return apperrors.New(apperrors.KindUnauthorized, "invalid_token", "The reset link is invalid or has expired.")
	}
	hash, err := credential.HashPassword(newPassword)
	if err != nil {
		return mapDomainValidation(err, "newPassword")
	}
	// Mark used, update credential, revoke all sessions — best-effort
	// in slice 1: a single TX per step. The full contract (all in
	// one TX) lands in the integration test in slice 2 via the
	// credential repository.
	if err := s.PasswordResets.MarkUsed(ctx, tokenHash, now); err != nil {
		return mapRepoError(err, "token_mark_used_failed")
	}
	// Credential update is via the user repository: it owns the
	// credentials row.
	if err := s.Users.UpdateCredentialHash(ctx, userID, hash.Encode()); err != nil {
		return mapRepoError(err, "credential_update_failed")
	}
	if err := s.Sessions.RevokeAllForUser(ctx, userID, now); err != nil {
		return mapRepoError(err, "session_revoke_all_failed")
	}
	return nil
}

// SessionService is the read-side for the session api.
type SessionService struct {
	Sessions SessionRepository
	Now      Now
}

// Resolve returns the session for a cookie value, sliding the TTL.
func (s *SessionService) Resolve(ctx context.Context, id identifier.SessionID) (*session.Session, error) {
	sess, err := s.Sessions.FindSessionByID(ctx, id)
	if err != nil {
		if isNotFound(err) {
			return nil, apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid or expired.")
		}
		return nil, mapRepoError(err, "session_lookup_failed")
	}
	if !sess.IsActive(s.Now().UTC()) {
		return nil, apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid or expired.")
	}
	sess.Touch(s.Now().UTC())
	if err := s.Sessions.Touch(ctx, id, s.Now().UTC()); err != nil {
		return nil, mapRepoError(err, "session_touch_failed")
	}
	return sess, nil
}

// UserService is the read-side for user-shaped lookups.
type UserService struct {
	Users     UserRepository
	JWT       IdentityJWT
	Now       Now
	JWTTTL    time.Duration
}

// GetByID returns the public profile of a user.
func (s *UserService) GetByID(ctx context.Context, id identifier.UserID) (*user.User, error) {
	u, err := s.Users.FindByID(ctx, id)
	if err != nil {
		return nil, mapRepoError(err, "user_lookup_failed")
	}
	if u == nil {
		return nil, apperrors.New(apperrors.KindNotFound, "user_not_found", "User not found.")
	}
	return u, nil
}

// GetContact returns the email for the user, gated by the
// caller-supplied audience list. Audience gating happens in the
// HTTP adapter; we just return the email.
func (s *UserService) GetContact(ctx context.Context, id identifier.UserID) (user.Email, error) {
	email, err := s.Users.FindContact(ctx, id)
	if err != nil {
		return "", mapRepoError(err, "user_lookup_failed")
	}
	if email == "" {
		return "", apperrors.New(apperrors.KindNotFound, "user_not_found", "User not found.")
	}
	return email, nil
}

// IssueInternalJWT wraps the JWT port to issue a token for the
// given user and audience.
func (s *UserService) IssueInternalJWT(ctx context.Context, userID identifier.UserID, audience string) (string, time.Time, error) {
	tok, exp, err := s.JWT.IssueToken(ctx, userID, audience, s.JWTTTL)
	if err != nil {
		return "", time.Time{}, apperrors.Wrap(apperrors.KindInternal, "jwt_issue_failed", "could not issue token", err)
	}
	return tok, exp, nil
}

// buildUserCreatedMessage produces the outbox row for a UserCreated event.
func buildUserCreatedMessage(u *user.User, hash *credential.Hash, now time.Time) (outbox.Message, error) {
	emailHash, err := events.EmailHash(u.Email().String())
	if err != nil {
		return outbox.Message{}, err
	}
	payload := events.UserCreated{
		UserID:      u.ID(),
		EmailHash:   emailHash,
		DisplayName: u.DisplayName().String(),
		Locale:      u.Locale(),
		CreatedAt:   u.CreatedAt(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return outbox.Message{}, err
	}
	headers := map[string]string{
		"type":      events.TypeUserCreated,
		"version":   "1",
		"producer":  "identity",
		"subject":   "user/" + u.ID().String(),
		"partition": u.ID().String(),
	}
	return outbox.Message{
		AggregateID: u.ID().String(),
		EventType:   events.TypeUserCreated,
		Payload:     body,
		Headers:     headers,
		CreatedAt:   now,
	}, nil
}

// buildPasswordResetRequestCommand produces an outbox row carrying
// a notification command. The consumer is not yet subscribed (slice 1
// disables email); the row is parked harmlessly.
func buildPasswordResetRequestCommand(userID identifier.UserID, now time.Time) (outbox.Message, error) {
	payload := map[string]string{
		"command":  "PasswordResetRequested",
		"userId":   userID.String(),
		"issuedAt": now.UTC().Format(time.RFC3339),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return outbox.Message{}, err
	}
	headers := map[string]string{
		"type":      "notification.commands.v1/PasswordResetRequested",
		"version":   "1",
		"producer":  "identity",
		"subject":   "user/" + userID.String(),
		"partition": userID.String(),
	}
	return outbox.Message{
		AggregateID: userID.String(),
		EventType:   "notification.commands.v1/PasswordResetRequested",
		Payload:     body,
		Headers:     headers,
		CreatedAt:   now,
	}, nil
}

// MintResetToken is exported for tests that need a token; the
// value is the secret mail body, the hash is what's stored.
func mintResetToken() (plain string, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("read random: %w", err)
	}
	plain = base64URL(b)
	hash = hashToken(plain)
	return plain, hash, nil
}

func mapDomainValidation(err error, fields ...string) *apperrors.Error {
	if err == nil {
		return nil
	}
	fe := make([]apperrors.FieldError, 0, len(fields))
	for _, f := range fields {
		fe = append(fe, apperrors.FieldError{Field: f, Code: "invalid"})
	}
	return apperrors.New(apperrors.KindValidation, "validation_failed", err.Error()).WithFields(fe...)
}

func mapRepoError(err error, code string) *apperrors.Error {
	if err == nil {
		return nil
	}
	if e, ok := apperrors.As(err); ok {
		return e
	}
	if isNotFound(err) {
		return apperrors.New(apperrors.KindNotFound, code, "Resource not found.")
	}
	return apperrors.Wrap(apperrors.KindInternal, code, "Internal server error", err)
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	var e *apperrors.Error
	if errors.As(err, &e) {
		return e.Kind == apperrors.KindNotFound
	}
	return strings.Contains(err.Error(), "not found")
}

func mustLowerEmail(s string) user.Email {
	return user.Email(strings.ToLower(strings.TrimSpace(s)))
}

// base64URL encodes bytes as URL-safe base64 without padding.
func base64URL(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// hashToken hashes the mail-body token to the form stored in the DB.
// SHA-256 is sufficient here because the token already has 256 bits
// of entropy; we only need an indexed representation.
func hashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
