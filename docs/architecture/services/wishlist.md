# wishlist

Purpose: управляет вишлистами (свои и общие), их составом, membership
и операциями участников.

Owns (data):
- `wishlists` (id, title, kind, owner_user_id, created_at, updated_at, version)
- `wishlist_items` (id, wishlist_id, title, description, url, image_url,
  source ENUM('manual','catalog:<provider>'), catalog_ref_id NULL,
  reservation_status, reserved_by_user_id NULL, created_at, updated_at,
  removed_at NULL)
- `wishlist_members` (wishlist_id, user_id, role ENUM('owner','member','invited'),
  joined_at NULL, left_at NULL)
- `wishlist_audit` (action, actor_id, wishlist_id, payload, created_at)

Does NOT own:
- Users (Identity).
- Reservations (Reservation owns the active-reservation invariant).
- Public share links / invitations (Sharing owns).
- Catalog metadata (Catalog owns).

Public API:
- `POST /wishlists`
- `GET /wishlists/{id}`
- `GET /wishlists?mine=true` (cursor pagination)
- `PATCH /wishlists/{id}` (title, owner-side)
- `DELETE /wishlists/{id}` (owner only)
- `POST /wishlists/{id}/items`
- `PATCH /wishlists/{id}/items/{itemId}`
- `DELETE /wishlists/{id}/items/{itemId}`
- `POST /wishlists/{id}/members` (invite or invite+add)
- `DELETE /wishlists/{id}/members/{user_id}` (owner only)
- `POST /wishlists/{id}/transfer-ownership`
- `POST /wishlists/{id}/leave` (member leaves)
- `GET /wishlists/{id}/items` (member/owner)
- `GET /search?q=...` (own wishlists only)
- `GET /internal/wishlists/{id}` (snapshot, used by Sharing/Reservation)
- `GET /internal/wishlists/{id}/members` (snapshot for Authorization)

Publishes:
- `wishlist.events.v1: WishlistCreated`
- `wishlist.events.v1: WishlistItemsChanged` (add/update/remove)
- `wishlist.events.v1: WishlistMemberAdded`
- `wishlist.events.v1: WishlistMemberRemoved`
- `wishlist.events.v1: WishlistOwnershipTransferred`
- `wishlist.events.v1: WishlistDeleted`
- `notification.commands.v1: WishlistMemberAdded` (notification side)
- `notification.commands.v1: WishlistOwnershipTransferred`
- `notification.commands.v1: WishlistItemsChanged` (для подписчиков)

Consumes:
- `reservation.events.v1: ReservationCreated` → update item.reservation_status
- `reservation.events.v1: ReservationReleased` → clear status
- `reservation.events.v1: ReservationTransferred` → update item.reserved_by_user_id

SLA:
- p99 read < 150ms (cached), < 250ms cold.
- p99 write < 400ms.
- Availability 99.9%.

Failure mode:
- Wishlist down → пользователь не видит свои вишлисты и не может
  редактировать. Sharing публичный read может жить на stale-кэше.
- Reservation продолжает работать (его инвариант independent).
- Notification продолжает работать.

Owner: backend team.

Related ADRs:
- 0001, 0005, 0006, 0007.
