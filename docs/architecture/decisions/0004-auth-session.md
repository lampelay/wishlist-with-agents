# 0004. Authentication and session strategy

Date: 2026-08-13
Status: proposed

## Context

Авторизация — email/пароль. Один аккаунт на устройство. Только веб. Правила:

- Токены доступа **не** в `localStorage`.
- Нельзя доверять заголовку `X-User-Id` (AGENTS.md).
- Синхронная цепочка ≤ 2 hops.
- BFF/frontend skill: cookie-based session для веба.

Решение должно покрыть случаи: логин, регистрация, logout, «забыл пароль»,
а также работу публичных ссылок (unauthenticated) и SSR.

## Decision

### Архитектура

- **Identity** — единственный сервис, который владеет `users`, `credentials`,
  `sessions`, `password_reset_tokens`. Все credential checks — здесь.
- **BFF (Next.js)** — единственная точка, которая ставит cookie и проверяет
  сессию на входе. Браузер не ходит к Identity напрямую.
- **Trust boundary** — внутренние сервисы доверяют только подписанному
  `internal_jwt` (RS256, ключевая пара Identity), который BFF прокидывает
  в `Authorization: Bearer` (или gRPC metadata) на downstream-вызовы.
  Identity — единственный издатель ключа (JWKS endpoint).
- **Никакого X-User-Id**. Внутренние сервисы извлекают `userId` исключительно
  из проверенного JWT.

### Cookie session

- Cookie: `__Host-session`, `HttpOnly`, `Secure`, `SameSite=Lax` (MVP).
- Формат значения: opaque session id (128-bit random, base64url). Никакая
  PII/email/role в cookie не хранится.
- Storage: `sessions` в БД Identity (строки: `id`, `user_id`, `created_at`,
  `last_seen_at`, `ip`, `user_agent`, `expires_at`, `revoked_at NULL`).
- TTL: 14 дней, скользящий (sliding) при активности.
- Logout: `revoked_at` выставляется, cookie удаляется. Идempotency: повторный
  logout не ломает UI.
- «Забыл пароль» — Identity выдаёт `password_reset_token` (одноразовый,
  TTL 30 мин), отправляет email через Notification. БД пользователя не
  утекает.

### Login / register flow (sync ≤ 2 hops)

```
Browser → BFF (POST /auth/login) → Identity (POST /internal/login)
                                          ↳ verify password (Argon2id)
                                          ↳ create session
                                          ↳ set HttpOnly cookie via BFF
                                          ↳ return minimal profile
```

Это **1 sync hop** (BFF → Identity). BFF не вызывает downstream’ов для
логина. Identity в ответе отдаёт internal_jwt_for_downstream, BFF ставит
его в Authorization и сохраняет в свою in-memory map (или ревалидирует
на каждый запрос — выбираем на этапе реализации; дефолт — revalidate).

Доступ **только** через BFF. Identity’s `/auth/*` endpointы в public DNS
не выставляются.

### Регистрация

Аналогично: единый POST → BFF → Identity. Identity эмитит
`identity.events.v1: UserCreated` (для Notification «welcome email»
и для будущего read-model Sharing).

### Public wishlist (unauthenticated)

Sharing-сервис ходит по `share_token` (opaque, 128-bit), извлекает
wishlist-id + visibility, читает items через внутренний API Wishlist.
Тут **нет** сессии. Sharing не выдаёт user-specific данные.

### Password hashing

- Argon2id (RFC 9106), параметры по умолчанию из библиотеки.
- Rate limit на `/auth/login` через Redis (по IP + по email). 5 attempts / 15 min.

### Внутренняя авторизация между сервисами

- `internal_jwt` (RS256) с `sub: userId`, `exp: 5min`, `aud: <target-service>`.
- Каждый сервис публикует JWKS Identity через сервис-discovery (k8s Service
  + ConfigMap с URL JWKS). Локальный кэш JWKS с TTL 5min.
- mTLS в k8s — дополнительно (через service mesh Istio/Linkerd), но не
  обязательно для MVP. Peer-authentication упрощает story, заменяется
  trust внутренней сети в docker-compose.

## Consequences

- Плюсы: cookie httpOnly-only — нет XSS-token-theft. BFF = единственная
  точка trust → revocation, sliding TTL, единый формат JWT для downstream.
- Минусы: BFF привязывает к Identity. Если BFF упал — никто не логинится.
  Это acceptable: Identity доступен без BFF, но log-in требует BFF.
- Logout полностью серверный (revoke в БД). Compromised cookie =
  до `revoked_at`. Защита от replay — короткий TTL sliding.
- CORS: BFF — единственный origin приложения, CORS не нужен. Если будет
  отдельный API-host — пересмотреть.

## Alternatives considered

- **JWT-only без DB-сессии.** Отвергнут: нельзя revoke; ротация ключей
  сложнее; userId в JWT — privacy concern.
- **Sessions in Redis.** Рассмотрен как опция для scale-out Identity. В MVP
  Identity — single-pod, сессии в БД. Переезд в Redis — отдельный ADR при
  выходе за нагрузку.
- **OIDC через внешний провайдер (Auth0, Keycloak).** Зрело и хорошо, но
  добавляет внешнюю зависимость. Допустимо в будущем, не в MVP.
- **Длинный JWT в cookie.** Отвергнут: revocation невозможен.

## Related

- ADR 0001 — Identity — owner users
- ADR 0002 — стек (Go + Argon2id + Redis)
- ADR 0008 — Notification (для password reset email)
