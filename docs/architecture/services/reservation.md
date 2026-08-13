# reservation

Purpose: бронирование подарков в общих вишлистах; гарантирует, что
на один item существует не более одной активной брони.

Owns (data):
- `reservations` (id, item_id, wishlist_id, user_id, status
  ENUM('active','released','transferred'), created_at, updated_at, released_at NULL)
  — partial unique index `(item_id) WHERE status='active'`
- `reservation_saga` (id, saga_type, state ENUM('started','validated',
  'reserved','released','transferred','failed','rejected'), payload, error,
  created_at, updated_at)
- `reservation_inbox` (message_id PRIMARY KEY, processed_at, result_hash)
- `reservation_outbox` (id, aggregate_id, type, payload, headers, created_at,
  sent_at NULL)
- `membership_projection` (wishlist_id, user_id, role, source_event_id,
  updated_at) — локальный read-model, проекция из wishlist.events.v1

Does NOT own:
- Wishlist/items (Wishlist).
- Items.reservation_status (Wishlist owns the column; Reservation owns the
  invariant).
- Users (Identity).

Public API:
- `POST /reservations` (item_id, idempotency-key)
- `DELETE /reservations/{id}` (release own)
- `POST /reservations/{id}/transfer` (to_user_id)
- `GET /reservations/{id}`
- `GET /items/{item_id}/reservation` (current active)
- `GET /internal/wishlists/{id}/members` (read from local projection)

Publishes:
- `reservation.events.v1: ReservationCreated`
- `reservation.events.v1: ReservationReleased`
- `reservation.events.v1: ReservationTransferred`
- `notification.commands.v1: ReservationCreated`
- `notification.commands.v1: ReservationReleased`
- `notification.commands.v1: ReservationTransferred`

Consumes:
- `wishlist.events.v1: WishlistMemberAdded` → update `membership_projection`
- `wishlist.events.v1: WishlistMemberRemoved` → update projection
- `wishlist.events.v1: WishlistOwnershipTransferred` → update projection
- `wishlist.events.v1: WishlistItemsChanged` (item removed) → release hold
  (compensation, idempotent)

SLA:
- p99 write < 300ms (INSERT + outbox).
- Availability 99.5% (бронирование — горячая, но degraded mode сохраняется:
  см. failure mode).

Failure mode:
- Reservation down → нельзя забронировать / снять / передать. UI показывает
  «сервис бронирования недоступен, попробуйте позже». Wishlist read-only
  работает. Notification не зависит.
- Payment не затронут (его нет в MVP).

Owner: backend team.

Related ADRs:
- 0001, 0003, 0006.
