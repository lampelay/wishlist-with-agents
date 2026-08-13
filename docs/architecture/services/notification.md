# notification

Purpose: доставка уведомлений (email в MVP, push позже); рендер шаблонов,
учёт prefs, audit-журнал.

Owns (data):
- `templates` (id, name, version, channel, subject, body_locale, vars schema)
- `recipient_prefs` (user_id, kind, channel, enabled, mute_until NULL, locale)
- `notification_log` (id, user_id, channel, template_id, vars, status
  ENUM('queued','sent','failed','bounced'), provider_id, sent_at NULL,
  error NULL, created_at)
- `notification_inbox` (message_id PRIMARY KEY, processed_at, result_hash)
- `notification_outbox` (id, aggregate_id, type, payload, headers, created_at,
  sent_at NULL)

Does NOT own:
- User contact info (Identity owns; Notification reads via API).
- Templates ownership of source code (templates in DB, code-migration driven).

Public API:
- `GET /notification/prefs/{user_id}` (BFF)
- `PATCH /notification/prefs/{user_id}`
- `GET /notification/log/{user_id}` (last N, BFF)
- `POST /internal/preview` (admin/test)

Publishes:
- (None — Notification is the consumer of commands.)

Consumes:
- `notification.commands.v1: *` (single consumer for all kinds)
- `identity.events.v1: UserCreated` → seed recipient_prefs with defaults
- `identity.events.v1: UserDeleted` → mark log rows pseudonymously

SLA:
- p99 from command to provider-accept < 5s.
- Delivery success (24h sliding) > 99.5%.
- DLQ depth alert > 0.

Failure mode:
- SMTP down → circuit breaker open; команды накапливаются в inbox;
  после half-open — догон. Email задерживается, но доходит.
- Identity API down → DELIVERY deferred (contact lookup fails);
  retry с бэкоффом; fallback на admin-алерт.
- Prefs API down → читаем последний кэш (1h TTL) или default.

Owner: backend team.

Related ADRs:
- 0001, 0003, 0004, 0008.
