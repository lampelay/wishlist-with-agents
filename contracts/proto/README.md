# `contracts/proto/`

This directory is intentionally empty in **slice 1** ("Identity + BFF
+ local login"). It is reserved for the in-process / service-to-service
gRPC contracts that the architecture may need later.

## Why it is empty right now

- ADR 0002 says internal transport is gRPC and external transport is
  OpenAPI/JSON. The slice-1 only builds **internal-touching** Identity
  endpoints and a BFF→identity proxy, both of which are HTTP/JSON in
  this slice — see ADR 0004 §"Login / register flow" and the note in
  `contracts/OPEN_QUESTIONS.md` about whether the BFF↔Identity hop stays
  on HTTP or migrates to gRPC.
- We follow YAGNI from the `microservice-architecture` skill: do not
  introduce a second contract format until the use case demands it.

## Which `.proto` files are likely to land here, and when

| File | Service pair | When it appears | Why |
| --- | --- | --- | --- |
| `identity/identity.proto` | `identity` ↔ `BFF` | Slice 1.5 (if we move BFF↔Identity off HTTP) | If gRPC wins the HTTP↔gRPC trade-off in OPEN_QUESTIONS, slice 2 will import this proto in the BFF. |
| `wishlist/wishlist.proto` | `wishlist` ↔ `sharing`, `wishlist` ↔ `reservation` | Slice 2 | `sharing.public_read_cache` and `reservation.membership_projection` both pull wishlist snapshots. A typed RPC beats HTTP here. |
| `reservation/reservation.proto` | `reservation` ↔ `wishlist` (item status), `reservation` ↔ `notification` | Slice 3 | Saga step "update read model" and the notification hand-off. |
| `sharing/sharing.proto` | `sharing` ↔ `wishlist`, `sharing` ↔ `notification` | Slice 4 | Share-link create / resolve / cache invalidation. |
| `catalog/catalog.proto` | `catalog` ↔ `wishlist` (import), `catalog` ↔ `BFF` (search) | Slice 5 | Provider SDK calls; bulk-fetch of items for import. |
| `notification/notification.proto` | `notification` ↔ `identity` (contact read), `notification` ↔ `BFF` (prefs/log) | Slice 6 | Read APIs the BFF aggregates. |

## Conventions when this directory becomes non-empty

These are the rules we will follow when we add files here. Documenting
them now means reviewers don't have to argue from scratch later.

1. **Buf module layout.** One folder per service. Each folder carries
   a `buf.yaml` declaring its own module and lint rules. We use
   `buf` (per ADR 0002). Bumping a proto is gated on
   `buf breaking --against 'git://<remote>#branch=vN'` in CI.
2. **Package = `<domain>.v<n>`.** Proto package names carry the major
   version. New major version = new package + new directory, the old
   one stays alive during migration.
3. **Field tags are forever.** Removing a field tag is reserved by
   tagging it `reserved N;`. Renumbering a tag is forbidden.
4. **Streaming.** Use server-streaming only where it earns its
   place (read-side write-back, bulk import). Don't reach for it
   because the framework made it easy.
5. **Authorization.** Every RPC carries a
   `google.api.routing` rule to extract `x-tenant` (we'll use
   `userId` from the internal JWT, see ADR 0004). Auth interceptor
   reads the bearer and rejects unauthenticated RPCs before they
   hit business logic.
6. **Errors.** Status codes are mapped to the same `Problem` JSON
   shape when surfaced via the BFF, with `traceId` stitched in by
   an OTel interceptor.
7. **Generated stubs.** Go: `services/<svc>/internal/gen/...`.
   Never hand-written; produced by `buf generate` in CI.

## How to know when to add a proto file

Ask three questions:

1. Is the call **internal** (service-to-service, not browser)?
2. Is the **volume** or **frequency** high enough that HTTP verb
   overhead or JSON parsing shows up in traces?
3. Is the contract **strongly typed** (no `map<string,google.protobuf.Any>`
   smuggling)?

If yes to all three, write the `.proto` here before the service that
uses it lands. If any answer is no, keep the call on HTTP/OpenAPI.

## Status

Empty on purpose. Reopen this README in the slice that adds the first
proto file.
