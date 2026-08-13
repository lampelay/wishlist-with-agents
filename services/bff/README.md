# bff

Web BFF + SSR frontend (Next.js App Router). Slice 1 of the
wishlist project.

See:
- `docs/architecture/services/bff.md` — one-pager.
- `docs/architecture/decisions/0004-auth-session.md` — auth
  strategy that this slice implements.
- `contracts/openapi/bff.yaml` — the browser-facing surface; this
  service is implemented against this contract.
- `contracts/openapi/identity.yaml` — the upstream service we
  proxy to.
- `contracts/OPEN_QUESTIONS.md` — entry #4 explains why
  `/api/wishlists` is a stub in this slice.

## What's inside

- `app/layout.tsx` — root layout (header + language slot).
- `app/page.tsx` — root redirect: `/wishlists` if logged in, `/login`
  otherwise.
- `app/login/page.tsx` — login form (server-rendered, posts to
  `/api/auth/login`).
- `app/register/page.tsx` — register form (server-rendered, posts
  to `/api/auth/register`).
- `app/wishlists/page.tsx` — protected page (middleware ensures
  auth). Slice-1 stub UI: greeting + logout button + placeholder.
- `app/api/auth/{register,login,logout}/route.ts` — proxy routes.
- `app/api/users/me/route.ts` — proxy route.
- `app/api/wishlists/route.ts` — slice-1 stub (`WishlistPageStub`).
- `app/api/healthz/route.ts` — parallel fan-out to every
  service's `/readyz` with a 2-second budget.
- `lib/server/fetch.ts` — typed HTTP client to identity. The single
  point that handles cookie forwarding, CSRF forwarding,
  `X-Forwarded-Service`, idempotency keys, timeouts, and trace
  propagation. The route handlers MUST go through this — no bare
  `fetch` to identity anywhere else.
- `lib/server/env.ts` — zod-validated env, fail-fast at startup.
- `lib/server/errors.ts` — BFF error envelope (`BffError`) and
  `problemResponse` helper. Mirrors `application/problem+json`.
- `lib/server/session.ts` — read-only cookie helpers.
- `lib/server/trace.ts` — trace id minting.
- `lib/contract/types.ts` — hand-mirrored TypeScript types from
  `bff.yaml` and `identity.yaml`. Slice 2 will replace this with
  generated types (`openapi-typescript`); see
  `contracts/README.md` §"Generation workflow".
- `middleware.ts` — auth guard for `/wishlists`.

## Run locally

```bash
cd services/bff
cp .env.example .env.local       # tweak if needed
pnpm install                     # or npm install
pnpm dev                         # or npm run dev
```

The dev server listens on `BFF_PORT` (default 3000). Without an
identity instance running, the auth endpoints will fail with
502/504 — the route handlers cannot sign in anyone. The
`/api/healthz` endpoint will show `identity: down` until the
upstream is reachable.

## Type-check

```bash
pnpm tsc --noEmit
```

Must be green before any slice is considered done.

## Smoke test (post-implementer)

Once the `identity` service is up and reachable on `IDENTITY_URL`:

```bash
# Register form-flow (browser-equivalent)
curl -i -X POST http://localhost:3000/api/auth/register \
  -H "Content-Type: application/x-www-form-urlencoded" \
  --data-urlencode "email=alice@example.com" \
  --data-urlencode "displayName=Alice" \
  --data-urlencode "password=correct-horse-battery-staple-42" \
  --data-urlencode "idempotencyKey=01HQ3G4F2NA8E2W7XYZB3PNQ8K"

# Should reply 303 to /wishlists with Set-Cookie (session + csrf).
# Follow the redirect in the browser to land on the protected page.

# JSON-flow (machine-readable, used by future SDK)
curl -i -X POST http://localhost:3000/api/auth/register \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 01HQ3G4F2NA8E2W7XYZB3PNQ8K" \
  -d '{"email":"alice@example.com","displayName":"Alice",\
       "password":"correct-horse-battery-staple-42"}'

# /api/users/me — needs the cookie from the previous response
curl -i http://localhost:3000/api/users/me \
  -H "Cookie: __Host-session=<opaque>"

# /api/wishlists — slice-1 stub
curl -i http://localhost:3000/api/wishlists \
  -H "Cookie: __Host-session=<opaque>"

# /api/healthz — aggregator
curl -i http://localhost:3000/api/healthz
```

## What this slice does NOT do

- Real wishlist CRUD (slice 2).
- Catalog / reservation / sharing / notification UIs (later slices).
- Persistent / persistent cross-tab session cache (slice 2+
  introduces TanStack Query on the client, with the same BFF
  surface).
- OIDC, "forgot password", email verification flows (slices 3+).
- SSR streaming.
- Dockerfile / compose / CI (devops agent owns).

## Hard rules this slice enforces

- No bearer tokens in `localStorage`. Cookies only.
- No `X-User-Id` headers outbound. Identity validates the session.
- All calls to identity go through `lib/server/fetch.ts`. No bare
  `fetch(url, ...)` outside that wrapper.
- Error responses are `application/problem+json` with `traceId`.
  No stack traces leaked.
- ≤ 2 sync hops on the user path. Login / register / logout / me
  are 1 hop (BFF → identity). `/api/wishlists` in slice 2 will
  be 1 hop (BFF → wishlist) and the real screen-load will be 1
  hop (browser → BFF).
