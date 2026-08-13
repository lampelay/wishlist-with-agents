# 0005. Shared wishlist model and ownership strategy

Date: 2026-08-13
Status: proposed

## Context

Требования:
- У вишлиста есть **владельцы** (один или более) и **участники** (гости).
- Состав владельцев и участников меняется.
- Владелец может передать владение.
- Участник общего вишлиста может бронировать подарки.
- Публичная ссылка и/или приглашение работают как механизмы шаринга.

Вопросы:
1. Как разграничить owner / member / public?
2. Где хранить membership? (выбран Wishlist — ADR 0001.)
3. Как Sharing узнаёт об изменениях membership?
4. Какие операции требуют согласия всех владельцев?

## Decision

### Модель данных (в Wishlist)

```
wishlist
  id          ULID
  title
  kind        ENUM('personal','shared')
  owner_user_id  ULID           -- один в любой момент
  created_at, updated_at

wishlist_member
  wishlist_id       FK wishlist
  user_id           FK (внешний id, без FK в БД — чужая сущность)
  role              ENUM('owner','member','invited')
  joined_at, left_at NULL
  -- unique (wishlist_id, user_id) where left_at IS NULL

wishlist_item
  id           ULID
  wishlist_id  FK
  title, description, url, image_url
  source       ENUM('manual','catalog:<provider>')
  catalog_ref_id   NULL
  reservation_status  ENUM('none','reserved') -- денормализованный флаг
  reserved_by_user_id NULL
  created_at, updated_at, removed_at NULL
```

`kind` — выводимое (есть хоть один member' role=owner кроме создателя → shared),
но в MVP хранится явно, чтобы не считать на каждый запрос.

### Роли и переходы

- **owner** — может всё: переименовать, удалить, добавлять/удалять items,
  приглашать, передавать владение, удалять вишлист. Один owner всегда
  присутствует (см. transfer semantics).
- **member** — может view, добавлять items, бронировать items, leave. Не может
  удалить вишлист или передать владение.
- **invited** — pending invite, ещё не принял. Видится только в `wishlist_member`
  с `role='invited'`, `joined_at IS NULL`.

### Owner transfer

- Только текущий owner. Передача = атомарно в одной DB-транзакции:
  1. Старый owner меняет role с `owner` на `member`.
  2. Новый owner (любой существующий member) с role `member` → `owner`.
  3. `wishlist.owner_user_id` обновляется.
- Если нового owner нет — Inviting-and-transferring допускается (пригласили
  нового, передали).
- Событие `wishlist.events.v1: WishlistOwnershipTransferred` эмитится
  через outbox. Sharing инвалидирует публичный кэш. Notification шлёт
  обоим.

### Membership change events

Все изменения membership пишутся в `wishlist_member` (insert/update) в той же
транзакции, что и outbox-события:

- `WishlistMemberAdded` (role, by_user_id)
- `WishlistMemberRemoved`
- `WishlistOwnershipTransferred` (from → to)
- `WishlistShared` (создана public link; не факт membership, но идёт от Sharing)

### Sharing read-through

Sharing-сервис держит таблицу `share_links(wishlist_id, token, visibility, ...)`
и кэш items для публичного read. Кэш обновляется через consumer
`wishlist.events.v1` (`WishlistItemsChanged`) — **cold-path read model**, не
источник истины. Источник — Wishlist. При обвале Sharing кэш стареет —
показывается stale-баннер «обновляется». Этот staleness surfaced, согласно
skill.

### Авторизация на операциях

В Wishlist все write-операции (добавить item, удалить, поменять membership)
требуют:
- internal_jwt с `sub=userId`;
- проверки, что userId ∈ `wishlist_member` с role ≥ owner (для owner-операций)
  или role ≥ member (для member-операций).

Один userId — один role. Никаких дублирующих строк `wishlist_member`
на одного юзера в wishlist (partial unique index).

### Edge cases

- **Удаление единственного owner.** Запрещено — должен сначала передать.
  UI ведёт пользователя через owner-transfer flow.
- **Удаление вишлиста.** Owner only. Каскадно: items, members, share_links
  (Sharing синхронизирует по событию).
- **Conflict при одновременной передаче владения.** Optimistic concurrency
  через `updated_at` / `version` на `wishlist`. Кто проиграл — API 409.
- **Membership race с reservation.** Бронирование не требует membership read
  через sync API — использует read-model. Если user был member’ом, но его
  только что убрали — см. ADR 0006.

## Consequences

- Плюсы: жёсткие инварианты в одной БД одной транзакцией; eventual consistency
  для Sharing и Notification; понятные границы авторизации.
- Минусы: Sharing имеет stale-cache, что означает eventual consistency в UI.
  UX должен это компенсировать (stale-баннер, pull-to-refresh).
- Membership — это «fast-changing» справочник, но он заперт в Wishlist и
  шарятся только события (не вся таблица).

## Alternatives considered

- **Membership в отдельном Membership-сервисе.** Отвергнут: membership
  всегда ко-транзакционна с wishlist (нельзя удалить вишлист без удаления
  членов). Разделение = постоянная сага вокруг базовых операций.
- **Sharing и Membership в одном сервисе.** Рассматривалось; отвергнуто
  из-за разных traffic profile (Sharing public read-heavy, Membership —
  transactional write). ADR 0001.
- **RBAC как отдельный сервис.** Избыточно для 2 ролей. Локальная проверка
  в Wishlist дешевле.

## Related

- ADR 0001 — Wishlist — owner memberships
- ADR 0006 — Reservation (использует read-model membership)
- ADR 0003 — broker/outbox для событий
