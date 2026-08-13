# sharing

Purpose: выдача публичных ссылок и приглашений; раздача guest-read
общих вишлистов по токену.

Owns (data):
- `share_links` (id, wishlist_id, token, visibility ENUM('public','link-only'),
  created_by, created_at, expires_at NULL, revoked_at NULL)
- `invitations` (id, wishlist_id, invited_email, invited_user_id NULL,
  token, status ENUM('pending','accepted','declined','revoked'),
  created_by, created_at, accepted_at NULL)
- `public_read_cache` (wishlist_id, payload JSONB, source_version,
  updated_at, stale_after)

Does NOT own:
- Wishlist items (Wishlist owns; Sharing reads via API + caches by event).
- Users (Identity).

Public API:
- `GET /share/{token}` (unauthenticated read of wishlist snapshot)
- `POST /wishlists/{id}/share-links` (owner)
- `DELETE /share-links/{id}` (owner)
- `POST /wishlists/{id}/invitations` (owner)
- `POST /invitations/{token}/accept` (recipient)
- `POST /invitations/{token}/decline` (recipient)

Publishes:
- `notification.commands.v1: InvitationCreated`
- `notification.commands.v1: InvitationAccepted`
- `notification.commands.v1: InvitationDeclined`
- `wishlist.events.v1: WishlistShared` (consumed by Wishlist for audit)

Consumes:
- `wishlist.events.v1: WishlistItemsChanged` → invalidate public_read_cache
- `wishlist.events.v1: WishlistDeleted` → drop cache, revoke share_links
- `wishlist.events.v1: WishlistOwnershipTransferred` → keep cache, log
- `identity.events.v1: UserDeleted` → drop invitations tied to user email
  (best-effort)

SLA:
- p99 public read < 100ms (cache hit), < 600ms (cache miss + Wishlist).
- Availability 99.9% (public read — must be high).

Failure mode:
- Sharing down → public link 5xx; in-app invite management недоступен.
  Stale cache в Sharing допустим (банер «обновляется»).
- Owner flow в Wishlist не зависит от Sharing.

Owner: backend team.

Related ADRs:
- 0001, 0004, 0005.
