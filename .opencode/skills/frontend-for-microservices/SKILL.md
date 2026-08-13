---
name: frontend-for-microservices
description: Use when connecting a web frontend to a microservice backend — designing a BFF (backend-for-frontend), API gateway routing, aggregating multiple services for one screen, auth/session and token handling in the browser, client-side caching and optimistic UI over eventual consistency, or deciding whether to use micro-frontends. Triggers on "BFF", "API gateway", "агрегация запросов", "микрофронтенды", "module federation", "auth в браузере", "JWT в localStorage", "SSR", "оптимистичный UI".
---

# Frontend for a microservice backend

The browser must never see the service topology. If a screen has to call five
services and know their names, the backend has leaked its internal structure
into the client, and every refactor becomes a coordinated frontend release.

## Gateway vs BFF — they are different things

- **API gateway**: infrastructure. TLS termination, routing, authn, rate
  limiting, request size limits, CORS, WAF. It does not know your domain and
  must contain no business logic.
- **BFF**: an application owned by the frontend team. It aggregates and reshapes
  data for specific screens, hides internal service boundaries, and holds
  UI-specific composition logic.

Have the gateway from day one. Add a BFF when a screen needs data from more
than one service, or when the client shape diverges meaningfully from the
domain APIs. One BFF per client type (web, mobile, partner) — that is the point
of the pattern; a single "universal BFF" degrades back into a shared monolith
with every client's compromises baked in.

Never let the BFF grow its own database or domain rules. It is a composition
and adaptation layer. State belongs to the owning service.

## Aggregation rules for the BFF

- Fan out to services **in parallel**, not sequentially; a screen's latency is
  the slowest call, not the sum.
- Every downstream call has a timeout, and the BFF returns a partial response
  with an explicit per-section error rather than failing the whole screen when a
  non-essential section is unavailable.
- Classify each section of a screen as essential or optional up front, and
  degrade the optional ones.
- The BFF passes the trace context through and appears as a span in the same
  trace — otherwise the most common "the page is slow" complaint is undebuggable.
- Cache per-screen responses where the data tolerates it, with an explicit TTL
  and a documented invalidation path.
- Do not put retries in the BFF *and* in the client *and* in the gateway. Pick
  one layer.

GraphQL is a legitimate BFF implementation when clients have genuinely diverse
data needs. It is not a way to expose the whole backend graph: keep the schema
designed for the UI, guard against unbounded queries (depth/complexity limits,
persisted queries), and solve N+1 with batching.

## Auth and session

- Tokens belong in **HttpOnly, Secure, SameSite cookies** issued by the BFF.
  Access tokens in `localStorage` are readable by any XSS and should be treated
  as a finding, not a tradeoff.
- Use the BFF-as-confidential-client pattern: OIDC authorization code + PKCE
  handled server-side by the BFF, which holds the refresh token and exchanges
  cookies for upstream tokens. The browser never handles a refresh token.
- Short-lived access tokens; refresh handled transparently by the BFF with
  concurrent-request coalescing so ten parallel calls trigger one refresh.
- Downstream services validate tokens themselves (signature, issuer, audience,
  expiry) and do their own authorization. "The gateway already checked" is not
  an authorization model — a service must be safe when called from inside the
  cluster.
- Propagate the caller identity as a signed token, never as a plain
  `X-User-Id` header that any in-cluster caller can forge.
- CSRF protection on cookie-authenticated mutating requests
  (SameSite=Lax/Strict plus a token for cross-site flows).
- Logout invalidates server-side session state, not just the cookie.

## Living with eventual consistency in the UI

This is where microservice backends most visibly hurt the user experience.
Handle it deliberately:

- After a write that propagates asynchronously, do not immediately re-read a
  projection and render "not found" — the user just did the thing.
- Options, in order of preference: return the resulting state from the write
  endpoint; read-your-own-writes routing for the writer's session; optimistic UI
  with a clear pending state; explicit "processing" status with polling or a
  push update.
- Surface async outcomes: if a saga can fail after the user's request succeeded
  (payment declined later), the UI needs a real place to show that — a status on
  the entity, a notification, an inbox. A fire-and-forget request with no
  visible outcome is a support ticket generator.
- Send an idempotency key from the client on submits, so a double-click or a
  retry after a flaky connection does not create two orders.
- Disable-and-show-progress on submit, but rely on the server-side idempotency
  key as the actual guarantee.

## Client-side data

- Use a server-state library (TanStack Query, RTK Query, SWR, or the framework's
  loader/cache) rather than hand-rolled fetch-and-useState. You need caching,
  deduplication, retry, and invalidation, and hand-rolling them produces subtle
  staleness bugs.
- Types for API responses are **generated from the contracts**, not hand-written.
  A drifted hand-written interface is a runtime error waiting for production.
- Invalidate caches by the entity/tag affected by a mutation, not by blanket
  refetching everything.
- Show three states for every remote read: loading, error with a retry, empty.
  Distinguish empty from error — they mean different things to the user.
- Never depend on response field order or on undocumented fields; tolerate new
  fields and unknown enum values without crashing.

## Micro-frontends: default to no

Micro-frontends solve an organizational problem — multiple teams deploying
parts of one UI independently. They cost you: shared dependency and version
management, duplicated runtime weight, cross-app state and routing complexity,
visual inconsistency, and much harder debugging.

Use them only when all of these are true:

- Several teams own distinct, large areas of the same UI
- They must deploy on independent schedules
- The areas are genuinely separable in the user's mental model

Otherwise build a modular single app with clear module boundaries and a
component library. "Our backend is microservices, so our frontend should be
micro-frontends" is not a reason — the two decompositions answer different
questions.

If you do adopt them: one composition strategy (Module Federation, or
route-level composition at the edge), a shared design system as a versioned
package, a documented contract for cross-app navigation and shared auth state,
and a single owner for the shell.

## Performance at the edge

- Serve the SPA/SSR assets from a CDN; the BFF handles only data.
- Cache-Control discipline: immutable hashed assets, short TTL or no-store for
  HTML and personalised data.
- Watch the number of round trips per screen; a BFF exists to collapse them.
- Server-render or stream the first meaningful view where SEO or first-paint
  matters; keep the BFF's aggregation on the server path so the browser makes
  one request.
- Compress responses; measure payload size per screen and treat regressions as
  bugs.

## Review checklist

- [ ] Browser never calls internal services directly or knows their names
- [ ] Gateway handles TLS/authn/rate limiting and contains no domain logic
- [ ] BFF exists per client type when aggregation is needed, and owns no data
- [ ] Downstream fan-out is parallel, timeout-bounded, with partial degradation
- [ ] Trace context flows from browser through BFF into services
- [ ] Tokens in HttpOnly/Secure/SameSite cookies; no tokens in localStorage
- [ ] Refresh tokens held server-side; refresh requests coalesced
- [ ] Every service validates tokens and authorizes independently
- [ ] Identity propagated as a signed token, not a forgeable header
- [ ] CSRF protection on cookie-auth mutations
- [ ] Eventual consistency handled with pending states or returned state
- [ ] Client sends idempotency keys on submits
- [ ] API types generated from contracts
- [ ] Loading / error+retry / empty states for every remote read
- [ ] Micro-frontends justified by team topology, or not used
