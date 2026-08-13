// Repository is the postgres-backed implementation of the
// app.UserRepository, app.SessionRepository, app.PasswordResetRepository,
// and outbox.Repository ports. All multi-row writes are wrapped in a
// single transaction so the outbox row is atomic with the business
// change (ADR 0003 §"Transactional outbox").
//
// The ID type stored in the outbox table is a bigint sequence.
// We pass ids around as int64 to avoid driver-level string -> bigint
// conversion surprises.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/domain/session"
	"github.com/wishlist/identity/internal/domain/user"
	"github.com/wishlist/identity/internal/outbox"
)

// Repository is the bundle of all concrete adapters.
type Repository struct {
	DB *sql.DB
}

// NewRepository returns a Repository backed by db.
func NewRepository(db *sql.DB) *Repository { return &Repository{DB: db} }

// UserRepository ---------------------------------------------------------

// InsertWithOutbox inserts a user row, a credential row, and an
// outbox row in the same transaction. Caller responsibility: the
// outbox Message has its payload + headers already marshalled.
func (r *Repository) InsertWithOutbox(ctx context.Context, u *user.User, hash string, msg outbox.Message) error {
	return r.runTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users (id, email, display_name, locale, created_at)
			VALUES ($1, $2, $3, $4, $5)
		`, u.ID().String(), u.Email().String(), u.DisplayName().String(), u.Locale(), u.CreatedAt()); err != nil {
			return fmt.Errorf("insert user: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO credentials (user_id, argon2_hash, updated_at)
			VALUES ($1, $2, $3)
		`, u.ID().String(), hash, u.CreatedAt()); err != nil {
			return fmt.Errorf("insert credential: %w", err)
		}
		if _, err := insertOutboxTx(ctx, tx, msg); err != nil {
			return err
		}
		return nil
	})
}

// FindByEmail returns the user + argon2 hash.
func (r *Repository) FindByEmail(ctx context.Context, email user.Email) (*user.User, string, error) {
	row := r.DB.QueryRowContext(ctx, `
		SELECT u.id, u.email, u.display_name, u.locale, u.created_at, u.deleted_at, c.argon2_hash
		FROM users u
		JOIN credentials c ON c.user_id = u.id
		WHERE u.email = $1
	`, email.String())
	return scanUser(row)
}

// FindByID returns the user.
func (r *Repository) FindByID(ctx context.Context, id identifier.UserID) (*user.User, error) {
	row := r.DB.QueryRowContext(ctx, `
		SELECT id, email, display_name, locale, created_at, deleted_at FROM users WHERE id = $1
	`, id.String())
	var idStr, email, name, locale string
	var createdAt time.Time
	var deletedAt sql.NullTime
	err := row.Scan(&idStr, &email, &name, &locale, &createdAt, &deletedAt)
	if err != nil {
		if IsNotFound(err) {
			return nil, outbox.ErrNotFound
		}
		return nil, fmt.Errorf("scan user: %w", err)
	}
	uid, err := identifier.ParseUserID(idStr)
	if err != nil {
		return nil, err
	}
	emailVO, err := user.ParseEmail(email)
	if err != nil {
		return nil, err
	}
	nameVO, err := user.ParseDisplayName(name)
	if err != nil {
		return nil, err
	}
	var deleted *time.Time
	if deletedAt.Valid {
		t := deletedAt.Time
		deleted = &t
	}
	return user.Reconstruct(uid, emailVO, nameVO, locale, createdAt, deleted), nil
}

// FindContact returns the email for the user.
func (r *Repository) FindContact(ctx context.Context, id identifier.UserID) (user.Email, error) {
	var email string
	err := r.DB.QueryRowContext(ctx, `SELECT email FROM users WHERE id = $1 AND deleted_at IS NULL`, id.String()).Scan(&email)
	if err != nil {
		if IsNotFound(err) {
			return "", outbox.ErrNotFound
		}
		return "", fmt.Errorf("select user email: %w", err)
	}
	return user.Email(email), nil
}

// UpdateCredentialHash updates the credential row for the user.
func (r *Repository) UpdateCredentialHash(ctx context.Context, userID identifier.UserID, hash string) error {
	_, err := r.DB.ExecContext(ctx, `
		UPDATE credentials SET argon2_hash = $2, updated_at = $3 WHERE user_id = $1
	`, userID.String(), hash, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("update credential: %w", err)
	}
	return nil
}

// SessionRepository -----------------------------------------------------

// Insert appends a session row.
func (r *Repository) Insert(ctx context.Context, s *session.Session) error {
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, csrf_token, created_at, last_seen_at, expires_at, ip, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, s.ID().String(), s.UserID().String(), s.CSRFToken(), s.CreatedAt(), s.LastSeenAt(), s.ExpiresAt(), s.IP().String(), s.UserAgent())
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// FindSessionByID returns the session.
func (r *Repository) FindSessionByID(ctx context.Context, id identifier.SessionID) (*session.Session, error) {
	row := r.DB.QueryRowContext(ctx, `
		SELECT id, user_id, csrf_token, created_at, last_seen_at, expires_at, revoked_at, ip, user_agent
		FROM sessions WHERE id = $1
	`, id.String())
	return scanSession(row)
}

// Revoke marks the session as revoked.
func (r *Repository) Revoke(ctx context.Context, id identifier.SessionID, now time.Time) error {
	_, err := r.DB.ExecContext(ctx, `UPDATE sessions SET revoked_at = $2 WHERE id = $1`, id.String(), now)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// RevokeAllForUser marks every active session for the user as revoked.
func (r *Repository) RevokeAllForUser(ctx context.Context, uid identifier.UserID, now time.Time) error {
	_, err := r.DB.ExecContext(ctx, `
		UPDATE sessions SET revoked_at = $2 WHERE user_id = $1 AND revoked_at IS NULL
	`, uid.String(), now)
	if err != nil {
		return fmt.Errorf("revoke all sessions: %w", err)
	}
	return nil
}

// Touch advances the sliding TTL.
func (r *Repository) Touch(ctx context.Context, id identifier.SessionID, now time.Time) error {
	_, err := r.DB.ExecContext(ctx, `
		UPDATE sessions SET last_seen_at = $2 WHERE id = $1
	`, id.String(), now)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// PasswordResetRepository ----------------------------------------------

// InsertWithOutbox inserts the reset row alongside the outbox row.
func (r *Repository) InsertPasswordResetWithOutbox(ctx context.Context, userID identifier.UserID, tokenHash string, expiresAt time.Time, msg outbox.Message) error {
	return r.runTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO password_reset_tokens (id, user_id, token_hash, expires_at, created_at)
			VALUES (gen_random_uuid()::text, $1, $2, $3, $4)
		`, userID.String(), tokenHash, expiresAt, time.Now().UTC()); err != nil {
			return fmt.Errorf("insert reset token: %w", err)
		}
		if _, err := insertOutboxTx(ctx, tx, msg); err != nil {
			return err
		}
		return nil
	})
}

// FindByTokenHash returns the user + expiry + used_at for a token.
func (r *Repository) FindByTokenHash(ctx context.Context, tokenHash string) (identifier.UserID, time.Time, *time.Time, error) {
	var userID string
	var expiresAt time.Time
	var usedAt sql.NullTime
	err := r.DB.QueryRowContext(ctx, `
		SELECT user_id, expires_at, used_at FROM password_reset_tokens WHERE token_hash = $1
	`, tokenHash).Scan(&userID, &expiresAt, &usedAt)
	if err != nil {
		if IsNotFound(err) {
			return "", time.Time{}, nil, outbox.ErrNotFound
		}
		return "", time.Time{}, nil, fmt.Errorf("select reset token: %w", err)
	}
	uid, err := identifier.ParseUserID(userID)
	if err != nil {
		return "", time.Time{}, nil, err
	}
	if usedAt.Valid {
		t := usedAt.Time
		return uid, expiresAt, &t, nil
	}
	return uid, expiresAt, nil, nil
}

// MarkUsed sets used_at on the token row.
func (r *Repository) MarkUsed(ctx context.Context, tokenHash string, now time.Time) error {
	_, err := r.DB.ExecContext(ctx, `UPDATE password_reset_tokens SET used_at = $2 WHERE token_hash = $1`, tokenHash, now)
	if err != nil {
		return fmt.Errorf("mark used: %w", err)
	}
	return nil
}

// PurgeExpired deletes tokens whose expiry is in the past.
func (r *Repository) PurgeExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.DB.ExecContext(ctx, `DELETE FROM password_reset_tokens WHERE expires_at < $1 AND used_at IS NULL`, now)
	if err != nil {
		return 0, fmt.Errorf("purge expired: %w", err)
	}
	return res.RowsAffected()
}

// OutboxRepository ----------------------------------------------------

// InsertOutbox writes a row outside any application transaction.
func (r *Repository) InsertOutbox(ctx context.Context, msg outbox.Message) error {
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO outbox (aggregate_id, type, payload, headers, created_at)
		VALUES ($1, $2, $3, $4, $5)
	`, msg.AggregateID, msg.EventType, []byte(msg.Payload), marshalHeaders(msg.Headers), msg.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert outbox: %w", err)
	}
	return nil
}

// ClaimBatch locks `limit` rows with FOR UPDATE SKIP LOCKED.
// Returns the rows; the caller publishes and then calls MarkSent.
func (r *Repository) ClaimBatch(ctx context.Context, limit int) ([]outbox.Record, error) {
	if limit <= 0 {
		limit = 100
	}
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `
		SELECT id, aggregate_id, type, payload, headers, created_at, sent_at
		FROM outbox
		WHERE sent_at IS NULL
		ORDER BY created_at ASC
		LIMIT $1
		FOR UPDATE SKIP LOCKED
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("claim batch: %w", err)
	}
	defer rows.Close()
	var out []outbox.Record
	for rows.Next() {
		var rec outbox.Record
		var headers []byte
		if err := rows.Scan(&rec.ID, &rec.AggregateID, &rec.EventType, &rec.Payload, &headers, &rec.CreatedAt, &rec.SentAt); err != nil {
			return nil, fmt.Errorf("scan outbox row: %w", err)
		}
		rec.Headers = unmarshalHeaders(headers)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit claim: %w", err)
	}
	return out, nil
}

// MarkSent marks rows as published. ids are the outbox primary
// keys, stored as bigint in the DB. The wire format is the decimal
// string; we use the bigint[] cast in SQL.
func (r *Repository) MarkSent(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := r.DB.ExecContext(ctx, `UPDATE outbox SET sent_at = $2 WHERE id = ANY($1::bigint[])`, toBigIntArray(ids), time.Now().UTC())
	if err != nil {
		return fmt.Errorf("mark sent: %w", err)
	}
	return nil
}

// Failed moves rows to the DLQ table.
func (r *Repository) Failed(ctx context.Context, ids []string, reason string) error {
	if len(ids) == 0 {
		return nil
	}
	return r.runTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO outbox_dlq (original_id, aggregate_id, type, payload, headers, created_at, failed_at, reason)
			SELECT id, aggregate_id, type, payload, headers, created_at, $2, $3
			FROM outbox WHERE id = ANY($1::bigint[])
		`, toBigIntArray(ids), time.Now().UTC(), reason); err != nil {
			return fmt.Errorf("insert dlq: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM outbox WHERE id = ANY($1::bigint[])`, toBigIntArray(ids)); err != nil {
			return fmt.Errorf("delete from outbox: %w", err)
		}
		return nil
	})
}

// LagSeconds returns the age of the oldest unsent row.
func (r *Repository) LagSeconds(ctx context.Context) (float64, error) {
	var secs sql.NullFloat64
	err := r.DB.QueryRowContext(ctx, `
		SELECT EXTRACT(EPOCH FROM (now() - MIN(created_at))) FROM outbox WHERE sent_at IS NULL
	`).Scan(&secs)
	if err != nil {
		return 0, fmt.Errorf("lag query: %w", err)
	}
	if !secs.Valid {
		return 0, nil
	}
	return secs.Float64, nil
}

// PendingCount returns the unsent row count.
func (r *Repository) PendingCount(ctx context.Context) (int, error) {
	var n int
	err := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE sent_at IS NULL`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count pending: %w", err)
	}
	return n, nil
}

// --------------------------------------------------------------------

// insertOutboxTx writes a row to the outbox in the given transaction.
func insertOutboxTx(ctx context.Context, tx *sql.Tx, msg outbox.Message) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO outbox (aggregate_id, type, payload, headers, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, msg.AggregateID, msg.EventType, []byte(msg.Payload), marshalHeaders(msg.Headers), msg.CreatedAt).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert outbox: %w", err)
	}
	return id, nil
}

// scanUser scans a user-shaped row.
func scanUser(row *sql.Row) (*user.User, string, error) {
	var idStr, email, name, locale, hash string
	var createdAt time.Time
	var deletedAt sql.NullTime
	err := row.Scan(&idStr, &email, &name, &locale, &createdAt, &deletedAt, &hash)
	if err != nil {
		if IsNotFound(err) {
			return nil, "", outbox.ErrNotFound
		}
		return nil, "", fmt.Errorf("scan user: %w", err)
	}
	uid, err := identifier.ParseUserID(idStr)
	if err != nil {
		return nil, "", err
	}
	emailVO, err := user.ParseEmail(email)
	if err != nil {
		return nil, "", err
	}
	nameVO, err := user.ParseDisplayName(name)
	if err != nil {
		return nil, "", err
	}
	var deleted *time.Time
	if deletedAt.Valid {
		t := deletedAt.Time
		deleted = &t
	}
	return user.Reconstruct(uid, emailVO, nameVO, locale, createdAt, deleted), hash, nil
}

// scanSession scans a session row.
func scanSession(row *sql.Row) (*session.Session, error) {
	var idStr, userIDStr, csrfToken, ipStr, userAgent string
	var createdAt, lastSeenAt, expiresAt time.Time
	var revokedAt sql.NullTime
	err := row.Scan(&idStr, &userIDStr, &csrfToken, &createdAt, &lastSeenAt, &expiresAt, &revokedAt, &ipStr, &userAgent)
	if err != nil {
		if IsNotFound(err) {
			return nil, outbox.ErrNotFound
		}
		return nil, fmt.Errorf("scan session: %w", err)
	}
	sid, err := identifier.ParseSessionID(idStr)
	if err != nil {
		return nil, err
	}
	uid, err := identifier.ParseUserID(userIDStr)
	if err != nil {
		return nil, err
	}
	var revoked *time.Time
	if revokedAt.Valid {
		t := revokedAt.Time
		revoked = &t
	}
	ip := net.ParseIP(ipStr)
	return session.Reconstruct(sid, uid, csrfToken, createdAt, lastSeenAt, expiresAt, revoked, ip, userAgent), nil
}

// runTx runs fn inside a transaction.
func (r *Repository) runTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// marshalHeaders encodes the headers map as JSON for storage.
func marshalHeaders(h map[string]string) []byte {
	if h == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(h)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// unmarshalHeaders decodes the headers map from JSON.
func unmarshalHeaders(b []byte) map[string]string {
	if len(b) == 0 {
		return map[string]string{}
	}
	h := map[string]string{}
	if err := json.Unmarshal(b, &h); err != nil {
		return h
	}
	return h
}

// toBigIntArray converts a slice of decimal strings into the
// pgx bigint[] literal form: "{1,2,3}".
func toBigIntArray(s []string) string {
	if len(s) == 0 {
		return "{}"
	}
	out := "{"
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	out += "}"
	return out
}

// silence errors import if unused.
var _ = errors.New
