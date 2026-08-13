# catalog

Purpose: абстракция «каталог-провайдер» для подсказок и импорта товаров;
содержит дефолтный провайдер и кэш.

Owns (data):
- `catalog_providers` (id, name, kind, config JSONB, enabled, created_at)
- `catalog_items_cache` (provider_id, provider_item_id, title, description,
  url, image_url, price_minor, currency, fetched_at, ttl_seconds)
- `catalog_search_cache` (provider_id, query_hash, results JSONB, fetched_at,
  ttl_seconds)

Does NOT own:
- Wishlist items (Wishlist owns even when item was imported from catalog;
  Catalog owns только cache).
- External provider systems (outside).

Public API:
- `GET /catalog/search?q=...&provider=...` (BFF → Catalog)
- `GET /catalog/items/{provider_id}/{provider_item_id}` (single)
- `POST /catalog/import` (returns payload intended for POST to wishlist)
- `GET /internal/catalog/providers` (admin)

Publishes:
- (None for MVP; catalog is read-only.)

Consumes:
- Nothing in MVP (нет обратной записи в каталог).
- Внешние API провайдеров (HTTP, с кэшированием по TTL).

SLA:
- p99 search < 300ms (cache hit).
- p99 external fetch < 2s (timeout-bound).
- Availability 99.5% (деградирует в offline-кэш).

Failure mode:
- Catalog down → пользователь не может искать в каталоге, но
  может добавлять items вручную. Нормальный degraded mode.
- Кэш остаётся до TTL; пользователь видит последний успешный snapshot.

Owner: backend team.

Related ADRs:
- 0001, 0002.
