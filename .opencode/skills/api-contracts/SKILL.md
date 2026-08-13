---
name: api-contracts
description: Use when defining, changing, reviewing, or versioning a service's synchronous API — OpenAPI/Swagger specs, protobuf/gRPC definitions, GraphQL schemas, REST resource design, error formats, pagination, idempotency of write endpoints, or backward-compatibility of a breaking change. Triggers on "openapi.yaml", "swagger", ".proto", "API contract", "версионирование API", "breaking change", "contract first".
---

# API contracts

Contracts are the only sanctioned coupling between services. They are
designed and reviewed before implementation, and they live in version control
as the single source of truth.

## Contract-first workflow

1. Write or change the contract file in `/contracts/<service>/`.
2. Review the diff for compatibility (see the compatibility rules below).
3. Generate server stubs and client SDKs from the contract.
4. Implement against the generated types. Never hand-write a client for
   another service's API.
5. Publish the generated client as a versioned artifact (or import it from the
   monorepo path).

Hand-written HTTP calls to another service are a defect: they drift silently.
If the stack has no generator, generate types at minimum, and wrap the calls in
one client module per upstream service.

## Choosing the contract format

| Format          | Use when                                                                 |
| --------------- | ------------------------------------------------------------------------ |
| OpenAPI (REST)  | Public/browser-facing APIs, external consumers, easy debuggability       |
| gRPC (protobuf) | Internal service-to-service, high call volume, streaming, strict typing  |
| GraphQL         | A BFF aggregating many backends for varied UI needs — not between services |
| AsyncAPI        | Documenting event/message channels (pair with the async skill)           |

Common shape: gRPC or typed HTTP inside, OpenAPI at the edge, GraphQL only at
the BFF. Do not expose gRPC directly to browsers; put a gateway or BFF in front.

## REST design rules

- Resources are plural nouns; verbs live in the HTTP method, not the path.
  `POST /orders`, `GET /orders/{id}`, not `POST /createOrder`.
- Status codes carry meaning: 201 with `Location` on create, 204 on delete,
  409 on conflict, 422 on semantic validation failure, 429 on rate limit.
- Never return 200 with an error body.
- IDs in public contracts are opaque strings (UUID/ULID), not database
  sequence integers — sequences leak volume and invite enumeration.
- Timestamps are RFC 3339 UTC strings with an explicit offset.
- Money is an integer minor unit plus a currency code, never a float.
- Enums are closed sets documented in the contract; clients must tolerate
  unknown values (treat as "other") so adding a value stays non-breaking.

### Errors: one shape everywhere

Use RFC 9457 (problem+detail) or one house format applied by every service:

```json
{
  "type": "https://errors.example.com/order-already-paid",
  "title": "Order already paid",
  "status": 409,
  "detail": "Order 01H... was paid at 2026-01-04T10:00:00Z",
  "instance": "/orders/01H...",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "errors": [{ "field": "amount", "code": "too_large" }]
}
```

Rules: machine-readable `type`/`code` is stable and documented; human `detail`
may change freely; always include the trace id; never leak stack traces, SQL,
or internal hostnames.

### Pagination

Use cursor (keyset) pagination for anything that can grow:
`GET /orders?limit=50&cursor=<opaque>` returning
`{ "items": [...], "nextCursor": "..." }`. Offset pagination degrades and
skips/duplicates rows under concurrent writes. `limit` has a documented
default and a hard maximum enforced server-side.

### Idempotency for writes

Any non-idempotent write reachable by a retrying client or broker consumer
accepts an `Idempotency-Key` header (or a `requestId` field). The server
stores key → response for a documented TTL and replays the stored response on
repeat. Without this, every retry policy in the system is a duplicate-data bug.

## Compatibility rules

A change is **non-breaking** if every existing client keeps working untouched:

- Adding a new optional field to a response
- Adding a new optional field with a default to a request
- Adding a new endpoint, or a new enum value clients treat as "other"
- Relaxing a validation constraint

A change is **breaking** — it needs a new version:

- Removing or renaming a field, endpoint, or enum value
- Changing a type, format, or unit (`int` → `string`, seconds → millis)
- Making an optional request field required, or tightening validation
- Changing the meaning of an existing field while keeping its name
- Changing a status code or error `type` a client branches on

Protobuf specifics: never reuse or renumber a field tag; mark removed fields
`reserved`; do not change a field's type or cardinality; adding a message field
or an RPC is safe.

Enforce this in CI with a contract diff tool (`oasdiff` for OpenAPI, `buf
breaking` for protobuf) that fails the build on breaking changes to a released
version.

## Versioning

- Version at the **major** level only, in the URL path (`/v1/orders`) or the
  gRPC package (`order.v1`). Semantic minor versions in a URL create churn for
  nothing since minor changes are compatible by definition.
- Run N and N+1 side by side during migration; do not break N to ship N+1.
- Deprecation: mark it in the contract, emit a `Deprecation` /`Sunset` header,
  measure per-consumer usage from telemetry, notify owners, remove only when
  usage is zero. Never remove on a schedule without checking usage.
- Internal APIs with a known, small consumer set may skip versioning and
  instead coordinate an atomic monorepo change — but only if the deploy order
  is provably safe.

## Expand/contract for a breaking change

The only safe way to make a breaking change without downtime:

1. **Expand** — add the new field/endpoint alongside the old; write both.
2. **Migrate** — move consumers to the new shape one at a time; backfill data.
3. **Verify** — confirm zero traffic on the old shape via telemetry.
4. **Contract** — remove the old shape.

Never skip step 3.

## Contract testing

Contract tests are the cheap defence against integration breakage:

- **Provider-side**: run the provider against the contract (schema validation
  of real responses, or provider verification of consumer pacts).
- **Consumer-side**: mock the upstream from the contract, so a contract change
  that breaks the consumer fails in the consumer's own test suite.

Both run in CI on every change to a contract file. Details in the
`microservice-testing` skill.

## Review checklist

- [ ] Contract file changed before implementation, and stored in `/contracts/`
- [ ] Clients/servers generated, not hand-written
- [ ] Compatibility diff run; breaking changes carry a new major version
- [ ] Error shape matches the house format and includes a trace id
- [ ] Collections use cursor pagination with a server-enforced max limit
- [ ] Non-idempotent writes accept an idempotency key
- [ ] No internal IDs, hostnames, or stack traces leaked in responses
- [ ] Deprecations have a sunset header and a usage-based removal plan
- [ ] Contract tests exist on both provider and consumer sides
