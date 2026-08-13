# identity

Purpose: ведёт учётные записи, креды и сессии; выпускает internal JWT
для downstream-сервисов.

Owns (data):
- `users` (id, email, display_name, locale, created_at, deleted_at NULL)
- `credentials` (user_id, argon2_hash, updated_at)
- `sessions` (id, user_id, created_at, last_seen_at, expires_at, revoked_at NULL,
  ip, user_agent)
- `password_reset_tokens` (id, user_id, token_hash, expires_at, used_at NULL)
- `email_verifications` (id, user_id, token_hash, expires_at, used_at NULL)

Does NOT own:
- Membership / wishlist (Wishlist owns; Identity knows user_id only).
- Wishlist items (Wishlist).
- Notification preferences (Notification).
- Recipient contact details resolved from a directory — Identity IS the contact
  source, but other services read via internal API, not via DB.

Public API (sync, internal via BFF):
- `POST /auth/register` (BFF-only)
- `POST /auth/login` (BFF-only)
- `POST /auth/logout` (BFF-only)
- `POST /auth/password-reset/request`
- `POST /auth/password-reset/confirm`
- `GET /internal/users/{id}` (read profile snapshot, all internal services)
- `GET /internal/users/{id}/contact` (email/phone; for Notification)
- `GET /internal/jwks.json` (public key set for downstream verification)
- `POST /internal/sessions/validate` (mTLS/mesh-only)

Publishes:
- `identity.events.v1: UserCreated`
- `identity.events.v1: UserDeleted`
- `identity.events.v1: PasswordResetRequested`

Consumes:
- Nothing (Identity is upstream of others).

SLA:
- p99 latency /auth/login < 200ms (excluding network).
- Availability 99.9% (login is a critical path).

Failure mode:
- Identity down → nobody can log in. Existing sessions continue to be valid
  until next rotate; BFF can still serve cached reads via Redis replica.
- Recommendation: alarm-fast, paging-fast, escalate-fast runbook.

Owner: backend team (single owner for MVP).

Related ADRs:
- 0001, 0002, 0004.
