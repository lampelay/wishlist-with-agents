# 0007. Search strategy for "my wishlists"

Date: 2026-08-13
Status: proposed

## Context

Требования:
- Глобального поиска нет.
- Нужен **поиск по своим вишлистам** (включая общие, где пользователь — owner/member).
- Поиск по полям: title of wishlist, title/description of items, url.
- Профиль нагрузки: на одного пользователя, низкая латентность, не оперирует
  по чужим данным.

Правила:
- Нет shared DB.
- Search не должен ходить в БД других сервисов.
- Sync chain ≤ 2 hops.

## Decision

### Архитектура

- **PostgreSQL full-text search** внутри Wishlist-БД. Никакого отдельного
  движка в MVP.
- Для каждого пользователя — **материализованное представление searchable**
  (по сути — denormalized project `search_index`), которое rebuildable
  по событиям wishlist.
- Запросы: пользователь шлёт `q` → BFF → Wishlist `GET /search?q=...` → там
  один SQL с `tsvector` + `tsquery` + фильтр `user_id = :me`.

### Почему Postgres FTS

- Уже есть Postgres, не добавляем компонент.
- `tsvector @@ tsquery` — битовая операция, лёгкая.
- Поддерживает `simple`/`english`/`russian` конфигурации (для проекта
  приоритет — русский язык).
- Веса: weight A (title wishlist), B (item title), C (item description), D (url).
- Ranking: `ts_rank_cd`.

### Schema

```sql
ALTER TABLE wishlist ADD COLUMN search_doc tsvector
  GENERATED ALWAYS AS (
    setweight(to_tsvector('russian', coalesce(title,'')), 'A')
  ) STORED;

ALTER TABLE wishlist_item ADD COLUMN search_doc tsvector
  GENERATED ALWAYS AS (
    setweight(to_tsvector('russian', coalesce(title,'')), 'B') ||
    setweight(to_tsvector('russian', coalesce(description,'')), 'C') ||
    setweight(to_tsvector('russian', coalesce(url,'')), 'D')
  ) STORED;

CREATE INDEX wishlist_search_idx ON wishlist USING GIN (search_doc);
CREATE INDEX wishlist_item_search_idx ON wishlist_item USING GIN (search_doc);
```

Эти GENERATED columns обновляются на INSERT/UPDATE автоматически — нет
отдельного job для индексации.

### Поисковый запрос

```sql
SELECT DISTINCT w.id, w.title, ts_rank_cd(w.search_doc, query) AS rank
FROM wishlist w
LEFT JOIN wishlist_item i ON i.wishlist_id = w.id AND i.removed_at IS NULL
WHERE query @@ w.search_doc OR query @@ i.search_doc
  AND w.id IN (
    SELECT wishlist_id FROM wishlist_member
    WHERE user_id = :user_id AND left_at IS NULL
  )
ORDER BY rank DESC
LIMIT 50;
```

User-id фильтрация — критично: данные не утекают. BFF не делает
post-filtering — Wishlist выдаёт только то, что владельцу.

### Изоляция

- Search read-path не ходит в БД Identity, Notification, Sharing — только
  в свою.
- Membership берётся из `wishlist_member` (своя таблица).
- Если membership-данные нужны в более широкой модели (для сортировки
  по «своим vs общим») — это уже есть в этой же БД.

### Альтернатива: отдельный read model

- Если Postgres-FTS перестанет справляться (после десятков тысяч items/user,
  или нужны facet/aggregations) — выделяем `wishlist_search` projection +
  отдельный движок (OpenSearch).
- ADR на это будет принят **только** при появлении бенчмарка-триггера.
- Сейчас — single source of truth = Postgres tsvector.

### Read-side stale

- Doc обновляется синхронно с write. Никакого лага.
- Если когда-нибудь выделим read model — staleness surfaced в UI
  («индекс обновляется»).

## Consequences

- Плюсы: ноль новых компонентов, изоляция, скорость, готовый синтаксис.
- Минусы: тяжёлые regexp-поиски (`prefix`, `wildcard`) — на FTS
  неудобны. Если понадобятся — пересмотр.
- Migration для GENERATED columns — expand/contract (ADR 0003): добавляем
  колонку, бэкфилл отдельным job, потом создаём индекс.

## Alternatives considered

- **OpenSearch / Elasticsearch.** Избыточно для MVP; плюс ещё один движок.
- **Типограф / Meilisearch.** Хороши для UX, но требуют отдельного индекса
  и rebuild-инфраструктуры.
- **Трим-фильтры в app-коде.** Плохая UX (LIKE всего), не масштабируется.
- **Shared DB с Identity / Sharing.** Запрещено правилами.

## Related

- ADR 0001 — Wishlist сервис
- ADR 0002 — Postgres as per-service DB
