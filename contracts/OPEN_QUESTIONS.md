# Open Questions

Things I found ambiguous while writing slice-1 contracts. **No ADR was
edited to resolve these** — that's the contract author's job only when
the answer is mechanical. Anything that affects consumers needs the
architect's call.

Each item below has a status:

- **🔴 blocking** — cannot start a parallel agent until the architect
  confirms.
- **🟡 needs ack** — I made a working assumption; please confirm or
  adjust.
- **✅ resolved** — closed; see the resolution block under the question
  for what was decided, when, and by whom. The question text itself is
  preserved as the audit trail.

---

## 1. Identity endpoint namespace: `/v1/auth/*` vs `/v1/auth/*` and reachability 🟡 → ✅ resolved (принято as-is)

**The question.** The brief asks for `POST /v1/auth/register`,
`POST /v1/auth/login`, etc. on `identity.yaml`. ADR 0004 §"Login /
register flow" says those endpoints are *not* in public DNS and that
the browser reaches them only via the BFF.

**What I did.** I published the full `v1/auth/*` contract on
`identity.yaml` (server-side contract; this is what implementer
codes against) and documented in the contract that
`X-Forwarded-Service: bff` is required and enforced at the
network layer (ingress / sidecar). BFF ↔ Identity in this slice is
HTTP/JSON.

**What the architect needs to confirm.**

- Is this OK? (i.e. the contract is published because that's what
  the service has on its port; the network policy, not the contract,
  enforces "browser can't reach it".)
- Or, would you rather the contract be split: `identity-public.yaml`
  (the BFF-callable surface) and `identity-internal.yaml` (JWKS,
  `internal/users/{id}`, `internal/sessions/validate`)? Right now
  they're combined because Identity only has one process; splitting
  into two OpenAPI docs would mean split code paths.

**Resolution.** Accepted as-is for slice 1. Single `identity.yaml`
with both the BFF-callable surface and the `/internal/*` surface,
with network-layer enforcement of `X-Forwarded-Service: bff` on the
`/v1/auth/*` paths. A future split into `identity-public.yaml` /
`identity-internal.yaml` is non-breaking (additive file in the repo)
and can happen when a second consumer of `/internal/*` lands and the
contract starts to feel crowded.

## 2. BFF↔Identity transport: HTTP or gRPC? 🟡 → ✅ resolved (принято as-is; gRPC later)

**The question.** Right now slice-1 has the BFF calling Identity
over plain HTTP (`POST {identity}/v1/auth/login`). ADR 0002 says
internal transport is gRPC; ADR 0004 has the BFF minting an
`internal-jwt`. If we wire BFF↔Identity over gRPC, the JWT can be
a metadata value cleanly; on HTTP it's a header.

**What I did.** HTTP for slice 1 to unblock implementer + BFF
implementer. The OpenAPI is written so this can be re-implemented
as gRPC without changing the public surface (cookie + JSON to the
browser).

**What the architect needs to confirm.** Migrate to gRPC in slice 2
(safer — `services/identity` and `services/bff` already speak Go and
TypeScript that can use `connect-go` / `buf`), or keep HTTP for the
foreseeable future. I lean gRPC.

**Resolution.** Accepted as-is. HTTP for slice 1; gRPC migration
deferred to a later slice. Documented in `contracts/README.md`
§"Internal transport: HTTP for now, gRPC later". The OpenAPI
shapes are transport-agnostic — JSON on the wire either way — so
the eventual gRPC switch is non-breaking for client generators and
consumers.

## 3. `/v1/users/me` vs `/internal/users/me` consistency 🟡 → ✅ resolved (принято as-is)

**The question.** The brief asks for `GET /v1/users/me`. The
identity one-pager (`docs/architecture/services/identity.md`) only
lists `GET /internal/users/{id}` for service-to-service reads.

**What I did.** I added `/v1/users/me` because the brief is
explicit. It is documented as "browser-via-BFF and BFF-only" (no
internal JWT audience check; cookie-session + CSRF).

**What the architect needs to confirm.** Are you happy with both
`/v1/users/me` (cookie, BFF-callable) AND `/internal/users/{id}`
(cookie-or-JWT, served for service-to-service callers) coexisting
on Identity? My recommendation is yes — the first is the
browser-shaped read, the second is for the services that already
have a JWT in hand.

**Resolution.** Accepted as-is. Both paths coexist on `identity.yaml`:
`/v1/users/me` is the BFF/cookie-shaped read; `/internal/users/{id}`
is the service-to-service read. They return the same `UserPublic`
shape in slice 1 — divergence (e.g. adding `emailHash` to one) is a
breaking change that lives behind `/v2`.

## 4. `WishlistPageStub` replacement shape 🟡 → ✅ resolved (принято as-is)

**The question.** In slice 1, `bff.yaml` returns
`{items: [], nextCursor: null}` from `GET /api/wishlists`. In
slice 2 we replace this with a real aggregator that paginates from
Wishlist.

**What I did.** I documented in `bff.yaml` `WishlistPageStub`'s
`description` that the shape will be REPLACED in slice 2 with a
new REQUIRED field, and that this is a v2 eventuality, not a
silent change to v1.

**What the architect needs to confirm.** Could we add the new
required fields to `/v2` of BFF only, or do you want a `/v1` →
`/v2` migration in the BFF as well? My current contract puts the
real implementation behind the same path `/api/wishlists` once
slice 2 lands; if that breaks a client that pinned the empty
shape, we will need to ship both in parallel.

**Resolution.** Accepted as-is for slice 1. The contract for
`WishlistPageStub` already carries the "will be REPLACED in slice 2"
notice in its description and is restricted to `/api/wishlists` —
no client outside the BFF + Implementer generator depends on it
yet. When slice 2 lands, the slice-2 contract author will land
`/v2/api/wishlists` in parallel if the new shape risks breaking
anything pinned to the empty stub.

## 5. Identity `UserPrivate` vs `UserPublic` — keep both? 🟡 → ✅ resolved

**The question.** I added `UserPublic` (no email, no hash) and
`UserPrivate` (email hash but no plaintext email). `UserPrivate`
is not yet referenced anywhere.

**What I did.** Kept `UserPrivate` declared and silence the
redocly `no-unused-components` rule by setting it to `warn`.
Implicit promise: once `/internal/users/{id}` is filled out,
`UserPrivate` becomes the response shape.

**What the architect needs to confirm.** OK to keep the unused
schema, or remove until it has a caller?

**Resolution.** `UserPrivate` removed from `contracts/openapi/identity.yaml`.
It will be restored when a caller for `/internal/users/{id}` actually
wants the `emailHash` field — at which point the schema will live in
`identity-internal.yaml` (the private surface) rather than in a
public/preview preview slot. Removed unused-component suppression note
from `contracts/redocly.config.yaml` (kept the rule at `warn` for
other forward-declared components like Notification event payloads).

## 6. `notification.commands.v1` as a single topic vs. per-kind topics 🟡 → ✅ resolved (принято as-is)

**The question.** I made `notification.commands.v1` a single topic
holding every command kind (imperative names). The one-pagers
mention publishing `notification.commands.v1: WishlistMemberAdded`
and several other kinds onto the same topic; ADR 0003 confirms
"any → notification".

**What I did.** One topic. Partition by `userId`. Single consumer
single subscriber group.

**What the architect needs to confirm.** Is this still right if/when
in-app delivery graduates to push notifications and the volume
grows? Per-user rate-limiting on a single partition can become a
hot partition if a power user triggers many commands. I left a
note in `notification.commands.v1.yaml` about this.

**Resolution.** Accepted as-is. Single topic `notification.commands.v1`
partitioned by `userId`. Hot-partition mitigation (per-user rate
limit, sub-partitioning by command kind, or fan-out to per-kind
topics) is a future, additive change — splitting one topic into
many requires a topic-rename expansion, which is a separate
breaking-change operation that will be planned when push volume
actually warrants it.

## 7. Error envelope — RFC 9457 vs house format 🔴 → ✅ resolved

**The question.** The api-contracts skill says "use RFC 9457 problem+detail
or one house format". Our skill rule treats them as equivalent. The
brief says "RFC 7807 + extension `traceId`".

**What I did.** I followed the brief literally — RFC 9457 shape
with our `traceId` extension. (RFC 9457 obsoletes 7807 and is a
strict superset; the brief's `7807` is correct in spirit, just
older.)

**What the architect needs to confirm.** No action — this is FYI.
The shipped shape matches the skill ("RFC 9457 / problem+detail")
and the brief ("RFC 7807 + extension"). If you actually want the
exact pre-9457 wording (it doesn't matter structurally) we can
adjust.

**Resolution.** No action required. The chosen shape (`Problem`
in `contracts/common/errors.yaml`) is RFC 9457 with the
`traceId` extension. RFC 9457 strictly supersedes RFC 7807, so
"RFC 7807 + extension" from the brief is satisfied by the chosen
implementation. Field set, `type` URL, `title`, `status`,
`detail`, `instance`, and our `traceId` extension match the skill
template verbatim.

## 8. In-app notifications only — which channels exist in `notification.commands.v1`? 🟡 → ✅ resolved

**The question.** The user confirmed "in-app notifications without
email" for MVP. But `identity.v1.yaml` exposes
`POST /v1/auth/password-reset/request`, which would normally
trigger an email. ADR 0004 calls out the password reset email
explicitly.

**What I did.** I did not publish a `PasswordResetRequested` event
on `identity.events.v1`. I added `passwordResetRequested` to
`notification.commands.v1` as a future-kind, since Notification
might still want to surface "we sent you a reset link" in the
in-app feed later — and a future slice can revive email.

**What the architect needs to confirm.** For MVP, do you want
`/v1/auth/password-reset/request` to be a no-op 202 (always
"accepted") or to expose a 501 ("not implemented, see UI")? Right
now it returns 202 and the contract does not promise a delivery.

**Resolution.** `POST /v1/auth/password-reset/request` stays at
**202 Accepted**. The producer side of the command contract —
Identity publishes `notification.commands.v1: PasswordResetRequested`
through the transactional outbox — stands as written. In slice 1
the Notification consumer is **not subscribed** to that command
kind (the email channel is disabled for in-app-only MVP).
That is semantically equivalent to a silent drop, which is the
correct behaviour for an in-app-only MVP: no delivery, no error,
no retry storm, no PII leak via email side-channel. When email
returns in a later slice the consumer is already wired up; we
only need to flip the subscription on. No contract change
required.

## 9. CSRF double-submit cookie vs synchronizer token 🟡 → ✅ resolved (принято as-is)

**The question.** I modeled CSRF as a separate `__Host-csrf` cookie
(double-submit cookie). The brief says "CSRF обязателен" without
specifying.

**What I did.** Double-submit cookie: identity sets a non-HttpOnly
companion `__Host-csrf` cookie alongside the session, BFF reads it
and forwards `X-CSRF-Token` on non-GETs. Documented in
`identity.yaml` headers/responses and `bff.yaml` parameters.

**What the architect needs to confirm.** OK with double-submit
cookie, or migrate to synchronizer-token-pattern later? SameSite=Lax
already covers most XSS scenarios for the wishlist app; double-submit
adds belt-and-braces without server-side state.

**Resolution.** Accepted as-is. Double-submit cookie for slice 1.
Migrating to a synchronizer-token-pattern later is a non-breaking
change for the contract — `identity.yaml` would add an issued token
to `AuthResult` (additive, optional response field) and require it
in a new header instead of / alongside the cookie — so we can
upgrade without a `/v2` bump.

## 10. `next` for slice 2 — wishlist contract owner 🔴 → ✅ resolved (deferred to dispatch)

**The question.** Slice 2 will fill in `wishlist.yaml` and add
real shapes to `membership.v1.yaml`. The brief only defines
identity and skeletons today.

**What I did.** Reserved the path namespace for `wishlist.yaml`
with stub prose that names the slice each path lands in.

**What the architect needs to confirm.** Whoever owns slice 2
(implementer / bff-frontend) should review `wishlist.yaml` BEFORE
writing any code, since the contract author team has an open
question: does slice 2 also extend `bff.yaml` with the real
`/api/wishlists` aggregation?

**Resolution.** Deferred to slice-2 dispatch. This is an
ownership/sequencing question, not a contract blocker: the
slice-1 skeleton in `wishlist.yaml` is structurally complete and
lint-clean, and the implementer / bff-frontend agents for slice 2
will receive a kickoff instruction that names the contract author
revisit. Closing here so slice-2 dispatch can open a fresh,
focused open-question file when it kicks off.

---

## How to add to this file

When the dispatch agent calls the contract author for a new question,
add it here under the next number and set its status. When the
architect resolves it, mark it as resolved (preserve the original
question above) with a short **Resolution.** block naming what was
decided. If it warrants an ADR change, raise an ADR — don't bury it
here. Do not delete the question — keep the trail.
