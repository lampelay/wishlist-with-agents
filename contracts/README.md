# Contracts — `contracts/`

This directory is the **source of truth** for every cross-service API and
event topic. Per the rules in `AGENTS.md`:

> Контракт до реализации. Любой синхронный API и любое событие сначала
> описываются в `contracts/`, ревьюятся, и только потом реализуются.
> Клиенты генерируются из контракта, не пишутся руками.

Who consumes what in this directory:

| Artefact | Consumer role |
| --- | --- |
| `openapi/<svc>.yaml` | **Implementer** (server stub) → builds the service. **BFF-frontend / client generator** → builds callers. **Tester** (contract tests). |
| `events/<domain>.<v>.yaml` | **Implementer of producer** (outbox row shape) + **implementer of consumer** (handler signature). **Tester** (idempotency, schema drift). |
| `common/*.yaml` | All services import these (Problem, pagination, idempotency). |
| `OPEN_QUESTIONS.md` | Architect + dispatch agent (any open ambiguity that consumers need resolved). |

---

## Layout

```
contracts/
  openapi/
    identity.yaml         full contract (slice 1)
    bff.yaml              browser-facing surface, proxies to services
    wishlist.yaml         skeleton — health + namespace stub (slice 2)
    reservation.yaml      skeleton — health only                  (slice 3)
    sharing.yaml          skeleton — health only                  (slice 4)
    catalog.yaml          skeleton — health only                  (slice 5)
    notification.yaml     skeleton — health only                  (slice 6)
  events/
    identity.v1.yaml                    full (slice 1)
    wishlist.v1.yaml                    skeleton — names only     (slice 2)
    reservation.v1.yaml                 skeleton — names only     (slice 3)
    membership.v1.yaml                  skeleton — names only     (slice 2)
    notification.commands.v1.yaml       skeleton — names only     (slice 6)
  proto/
    README.md                            empty by design; see README
  common/
    errors.yaml                          RFC 9457 Problem + traceId
    pagination.yaml                      cursor contract
    idempotency.yaml                     Idempotency-Key + 24h replay
  redocly.config.yaml                    CI lint config (Redocly CLI)
  README.md                             this file
  OPEN_QUESTIONS.md                     anything ambiguous we left for the architect
```

---

## Service boundaries, by file

```
Browser
   │
   ▼
bff.yaml            proxy surface; only the browser sees /api/* paths
   │
   ▼
identity.yaml       v1/auth/*, /v1/users/me, /internal/* (RS256 JWT)
wishlist.yaml       /v1/wishlists, /v1/wishlists/{id}/items, /internal/*
sharing.yaml        /v1/share/{token}, /v1/wishlists/{id}/share-links
reservation.yaml    /v1/reservations, /v1/items/{id}/reservation
catalog.yaml        /v1/catalog/search, /v1/catalog/items/{provider}/{id}
notification.yaml   /v1/notification/prefs/{userId}, /v1/notification/log/{userId}
```

The BFF is the **only** Origin the browser talks to. Per ADR 0004 and
the contract on `identity.yaml`:

- The cookie-based session is set ONLY by Identity (echoed via the
  BFF to the browser). No other service reads `__Host-session`.
- Identity's `/v1/auth/*` routes are reachable ONLY through the BFF
  on the internal network (`X-Forwarded-Service: bff` header is
  required on the ingress for those paths). DNS / mesh policy
  enforces this; the contract documents it for implementers.

---

## Event topology, by file

```
Producer                  Topic                           Partition key
─────────────────────────────────────────────────────────────────────
identity                  identity.events.v1              userId
wishlist                  wishlist.events.v1              wishlistId
wishlist                  membership.events.v1            wishlistId
reservation               reservation.events.v1           itemId
any service               notification.commands.v1        userId
```

Retention and partition counts are pinned in each `events/*.yaml`
`channels.<addr>.bindings.kafka` block. Re-check those before bumping
a retention: a contract bump and a Kafka retention change are
**separate** operations.

---

## Compatibility policy

### Versioning rules

- **Sync API.** Major version in the URL path: `/v1/...`.
  Minor versions are NOT in the URL — minor-by-definition is
  non-breaking, so a URL bump would lie about a real change.
- **Async API.** Major version in the **topic name**:
  `wishlist.events.v1`. Producers and consumers both reference the
  whole name; renaming a topic is effectively a new deployment.
- **Proto.** Major version in the package name: `<domain>.v1`.
  Implementation deferred (see `proto/README.md`).
- **Released versions stay until all consumers migrate.** A version
  is "released" once it has been deployed to any environment that
  served real traffic. From that moment on, it is governed by
  compat rules and may only be changed in additive ways.

### What is breaking (requires a new major version)

- Removing or renaming a field (request, response, or event payload).
- Removing or renaming a path, an operation, or a message type.
- Changing a field's type, format, or unit (`int → string`,
  `seconds → milliseconds`).
- Making an optional request/event field **required**.
- Tightening validation (e.g. `minLength: 8 → 12`).
- Changing the meaning of an existing field while keeping its name.
- Changing a status code on an established operation, OR changing
  the `type` of a Problem response a client branches on.
- Changing a Kafka topic name or partitioning key.
- Changing a protobuf field tag, name, or type.

### What is non-breaking

- Adding a new optional field to a response or event payload.
- Adding a new optional request field with a server-side default.
- Adding a new endpoint / RPC / message type.
- Adding a new enum value (consumers MUST treat unknown values
  as "other" — see `api-contracts` skill).
- Relaxing validation (e.g. `maxLength: 256 → 1024`).
- Adding a new `Problem` `type` URL or a new `code` inside a
  per-service enumeration.
- Adding a new optional header in a response.
- Adding a security scheme that previously was implicitly allowed
  (e.g. adding CSRF on a path that previously didn't require it
  is breaking; adding a new optional auth method on the same
  path is non-breaking).

### Internal transport: HTTP for now, gRPC later

Per ADR 0002 the planned internal transport between Go services is
gRPC (proto + an RPC framework such as `connect-go`). Slice 1 wires
BFF ↔ Identity over plain HTTP/JSON because it ships faster and the
OpenAPI surface does not change between transports — only the wiring
inside the implementer. Clients see JSON either way.

The migration to gRPC is **non-breaking** to the contract: the
on-the-wire JSON shapes, headers, status codes, and Problem envelopes
are identical, only the encoding/transport inside the cluster changes.
It is planned for a later slice when the second Go service lands and
mTLS / deadline propagation start paying off. The slice-1 OpenAPI /
AsyncAPI surface in this directory is the source of truth regardless
of which transport carries the bytes.

### Compat-diff command

The CI gate to enforce this is `redocly`. It is **not** a breaking-change
diff on its own; it is a structural linter + bundle. For actual
breaking-change detection on OpenAPI we recommend `oasdiff`
(https://github.com/oasdiff/oasdiff), which we will adopt in the
next slice.

**How to run the lint manually:**

```bash
# Lint everything
npx --yes @redocly/cli lint --config contracts/redocly.config.yaml contracts/openapi/*.yaml
npx --yes @redocly/cli lint contracts/events/*.yaml

# Bundle every service into a single self-contained OpenAPI doc
# (useful for client generation and for diff tools that don't follow refs)
npx --yes @redocly/cli bundle --config contracts/redocly.config.yaml \
  contracts/openapi/identity.yaml -o /tmp/identity.bundled.yaml
```

**How to run a breaking-change diff (when `oasdiff` lands):**

```bash
# Shows added/changed/removed operations between two versions
oasdiff diff contracts/openapi/identity.yaml \
  /path/to/old/identity.yaml \
  --format json \
  > /tmp/diff.json
oasdiff breaking contracts/openapi/identity.yaml \
  /path/to/old/identity.yaml \
  --exit-code-on err
```

The first slice (slice 1) establishes `v1` as the baseline.
`oasdiff` will be added in slice 2 along with the breaking-change
job in `.opencode/agents/ci`.

### Expand/contract for a breaking change (the only safe path)

Per the `api-contracts` skill, never ship a breaking change in one
go:

1. **Expand.** Add `/v2/...` and the new schema next to `/v1/...`.
   Both versions live; producer writes to both; consumer reads from
   either.
2. **Migrate.** Move callers one at a time. Telemetry gates the
   progress: monitor `requests_total{version="v1"}` and
   `requests_total{version="v2"}` per service.
3. **Verify.** Confirm zero traffic on the old shape for `≥ 14d`
   in each environment that needs to remove it.
4. **Contract.** Remove the old version. **One release after the
   verify step**, never in the same release as expand.

A completed expand/contract for this system will be checked into
`contracts/CHANGELOG.md` (created on first use).

---

## Generation workflow

We do not run client generation in slice 1. The placeholder command
that the implementer / bff-frontend agent will run on slice 2 is:

```bash
# TS client for the BFF (target: TypeScript, runtime: openapi-typescript)
npx --yes openapi-typescript contracts/openapi/bff.yaml \
  --output libs/clients/ts/bff.ts

# Go server stubs for a service (target: Go, framework: chi or gin)
# We will choose at service-scaffold time. Candidates: oapi-codegen, goverter.
```

Generated artifacts land in `libs/clients/<lang>/` and are versioned
alongside source. CI must fail if the generated file is checked in
but stale.

Stub-server scaffolding for contract tests (used by tester agent in
slices 2+) will use the same generated types and a tool such as
Pact or just an in-process Go fixture server.

---

## Smoke checks

A pre-commit gate we recommend once `oasdiff` is in:

```bash
# 1. Every contract lints clean.
npx --yes @redocly/cli lint --config contracts/redocly.config.yaml \
  contracts/openapi/*.yaml contracts/events/*.yaml

# 2. Bundle every openapi doc — fails if any cross-file $ref is broken.
for f in contracts/openapi/*.yaml; do
  npx --yes @redocly/cli bundle --config contracts/redocly.config.yaml \
    "$f" -o "/tmp/$(basename "${f%.yaml}").bundled.yaml"
done

# 3. Diff vs the latest `v<n>` baseline (when oasdiff is wired).
```

Adding `(2)` to CI is the first must-have for slice 2. Adding `(3)`
is the first must-have for any breaking-change attempt.
