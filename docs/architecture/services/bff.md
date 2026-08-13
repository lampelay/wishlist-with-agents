# bff

Purpose: web BFF + SSR-фронтенд на Next.js. Единственная точка trust для
cookie-сессии; агрегация нескольких backend-вызовов в один
UI-render, гарантируя ≤ 2 sync hops на пользовательском пути.

Owns (data):
- Собственных данных нет. Stateless. Может держать локальный кэш агрегаций
  в Redis (отдельный keyspace, TTL ≤ 30s) — не источник истины.

Does NOT own:
- Ничего из доменных данных. Только проксирует / агрегирует.

Public API (browser-facing):
- `GET /` (главная)
- `GET /wishlists`, `GET /wishlists/{id}`, `GET /wishlists/{id}/items`
- `POST /wishlists`, `POST /wishlists/{id}/items`, ...
- `GET /share/{token}` (unauthenticated)
- `POST /auth/login`, `POST /auth/register`, `POST /auth/logout`
- Server Actions / Route Handlers — единая точка браузерного API.

Publishes:
- (Прямо нет; все события генерируются доменными сервисами.)

Consumes:
- internal API всех сервисов через gRPC-клиенты (только типобезопасные
  stubs, сгенерированные из `/contracts/proto/`).
- OpenAPI-only на edge (для отладки), gRPC внутри.

SLA:
- p99 SSR home < 800ms.
- Availability 99.9% (web single point of presence).

Failure mode:
- BFF down → ничего не работает в web UI. Read-прокси через прямой
  REST API не предусмотрен в MVP (по требованию авторизации).
- Degraded: статические страницы рендерятся из последнего кэша
  (CDN/Next.js ISR), но write-операции невозможны.

Owner: web team.

Related ADRs:
- 0001, 0002, 0004.
