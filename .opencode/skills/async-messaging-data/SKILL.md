---
name: async-messaging-data
description: Use when working on messaging or data ownership between services — publishing/consuming domain events, choosing Kafka vs RabbitMQ vs SQS, transactional outbox, idempotent consumers, exactly-once vs at-least-once, sagas and compensations, event schema evolution, dead letter queues, CQRS read models, or per-service database ownership and migrations. Triggers on "Kafka", "RabbitMQ", "outbox", "saga", "eventual consistency", "идемпотентность", "DLQ", "event schema", "распределённая транзакция".
---

# Async messaging and data ownership

Two rules drive everything in this skill:

1. Each service owns its data exclusively; no other service touches its store.
2. Any cross-service write consistency is achieved by eventual consistency
   with compensations, never by a distributed transaction.

## Data ownership

- One service is the sole writer of a given table/collection. Others read via
  API or by projecting events into their own store.
- Physical isolation: separate database per service is the target. Separate
  schema with per-service credentials and zero cross-schema grants is the
  acceptable interim step — write it down as an ADR with a plan to split.
- Never expose a service's ORM entities or migration files to another service.
- Choose the store per service by access pattern (relational for
  transactional invariants, document for aggregates, KV for sessions, search
  index as a projection). Do not standardise on one engine for its own sake,
  but do not run six engines for four services either.

### Migrations

- Migrations ship with the service that owns the schema, versioned in its
  directory, applied at deploy time by a job/init step, never by hand.
- All migrations are **backward compatible with the running previous version**
  because old and new pods overlap during rollout. That means expand/contract:
  add a nullable column → deploy code writing both → backfill → deploy code
  reading new → drop old column in a later release. Never combine "add column"
  and "drop column" in one release.
- Rename = add + copy + switch + drop, across releases. No in-place renames.
- Long-running backfills run as separate idempotent, resumable jobs, not
  inside a migration that blocks the deploy.

## Events

### Kinds of message, chosen deliberately

| Kind             | Semantics                     | Naming                       |
| ---------------- | ----------------------------- | ---------------------------- |
| Domain event     | A fact that already happened  | past tense: `OrderPlaced`    |
| Command          | A request for someone to act  | imperative: `ReserveStock`   |
| Query/reply      | Sync-style over async         | avoid unless truly needed    |

Publish **events** to broadcast facts. Send **commands** to one known
recipient. Never publish an event whose name is really a command
(`SendEmail` is a command, not an event) — it makes the publisher depend on
the consumer's behaviour.

### Event payload shape

```json
{
  "id": "01HQ...",
  "type": "order.placed",
  "version": 1,
  "occurredAt": "2026-01-04T10:00:00Z",
  "producer": "order-service",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "subject": "order/01HQ...",
  "data": { "orderId": "01HQ...", "customerId": "...", "totalMinor": 12300, "currency": "EUR" }
}
```

Rules:

- Unique `id` for deduplication; `traceId` propagated for tracing continuity.
- Version the event type; document schemas in `/contracts/events/` (AsyncAPI
  or a JSON Schema / protobuf per type), reviewed like an API contract.
- Include the data consumers need to act, so they don't have to call back for
  every field. Do not dump the whole aggregate either — the payload is a
  contract, and every field in it is a commitment.
- Never put PII in events that fan out widely; reference by id and let
  authorised consumers fetch it.
- Schema evolution follows the same compatibility rules as APIs: adding
  optional fields is safe, removing/retyping is a new event version.
  Run both versions during migration.

### Ordering and partitioning

Order is only guaranteed per partition/key. Partition by the entity id that
needs ordered processing (e.g. `orderId`) so all events for one entity land in
one partition. Consumers must still tolerate out-of-order delivery across
different keys, and design handlers to be commutative where possible.

## Broker choice

| Broker             | Use when                                                                    | Cost                                     |
| ------------------ | --------------------------------------------------------------------------- | ---------------------------------------- |
| Kafka / Redpanda   | Event log, replay, many consumers of the same stream, high throughput, CQRS | Operational weight, partition management |
| RabbitMQ           | Task queues, routing, per-message ack/retry semantics, moderate volume      | No replay; log-style consumption is awkward |
| Cloud queue (SQS/PubSub) | You want zero ops and the managed semantics fit                        | Vendor coupling, fewer primitives        |
| Postgres-backed queue    | Small system, already have PG, want one less moving part               | Ceiling on throughput; revisit later     |

Pick one primary broker per system. A second one needs an ADR.

## Delivery guarantees

Assume **at-least-once** delivery. "Exactly-once" end-to-end does not exist
across a network and a database; what exists is at-least-once delivery plus an
idempotent consumer, which is observationally equivalent. Design for that.

### Transactional outbox (mandatory pattern)

A service must never write its database and publish to the broker in two
independent steps — a crash between them loses or fabricates events.

1. In the same local DB transaction as the state change, insert the event into
   an `outbox` table.
2. A separate relay (poller or CDC/Debezium) reads unpublished rows, publishes
   them to the broker, and marks them sent.
3. The relay is at-least-once; duplicates are handled by consumer idempotency.

Inbox counterpart: consumers record processed `messageId`s in an `inbox`
table (or a dedup store with TTL) inside the same transaction as their state
change, and skip messages already seen.

### Idempotent consumers

Every handler must be safe to run twice with the same message. In order of
preference:

1. Naturally idempotent operation (`set status = PAID`).
2. Unique constraint on a business key so the duplicate insert fails harmlessly.
3. Explicit dedup on `messageId` in the inbox table, in the same transaction.

An in-memory "seen" set is not deduplication — it dies with the process.

### Retries and DLQ

- Retry transient failures with exponential backoff plus jitter and a bounded
  attempt count; distinguish retryable (timeout, 503, lock contention) from
  permanent (validation failure, unknown schema) and do not retry the latter.
- After the bound, route to a **dead letter queue** carrying the original
  message, the error, the attempt count, and the trace id.
- A DLQ with no alert and no replay tool is a silent data-loss bucket. Ship
  both: alerting on DLQ depth, and a documented replay procedure.
- Poison-message protection: never let one bad message block a partition
  indefinitely; park it in the DLQ and advance.

## Sagas for cross-service workflows

For a business transaction spanning services, use a saga: a sequence of local
transactions where each step has a compensating action.

- **Orchestrated** (a coordinator service drives the steps): explicit,
  debuggable, easy to see the state machine. Default choice for anything with
  more than three steps or with money involved.
- **Choreographed** (each service reacts to events): fewer moving parts,
  but the workflow exists nowhere in the code and is hard to reason about.
  Acceptable for two or three simple steps.

Requirements for any saga:

- Persist saga state; a crashed coordinator resumes from the store.
- Each step is idempotent, and each compensation is idempotent.
- Compensations are semantic, not rollbacks: refund, release reservation,
  cancel — the earlier effect may already be visible to users.
- Timeouts on every step, with a defined action on expiry.
- Model unhappy paths explicitly (`payment_failed`, `stock_unavailable`) and
  expose the saga's terminal state to the user-facing surface.
- No two-phase commit across services. Ever.

## Read models / CQRS

When a service needs to query data owned elsewhere on a hot path, build a
local read model from that service's events:

- The projection is derived, disposable, and rebuildable from the log — never
  the source of truth.
- Keep a stored projection version so you can rebuild after a logic change;
  make rebuilds routine and tested.
- Surface staleness: users must not see a stale value presented as fresh.
  Show pending states, or read-your-own-writes for the writer's own session.
- Only introduce CQRS where the read/write asymmetry justifies it; it doubles
  the models and adds a consistency lag to every screen.

## Review checklist

- [ ] Single writer per dataset; no cross-service DB access
- [ ] Migrations are expand/contract and safe against the previous version
- [ ] Events are named as past-tense facts; commands are separate
- [ ] Event schemas versioned in `/contracts/events/` and reviewed
- [ ] Publishing goes through a transactional outbox, not a dual write
- [ ] Every consumer is idempotent by constraint or inbox dedup
- [ ] Retries are bounded with backoff + jitter; permanent errors not retried
- [ ] DLQ exists, is alerted on, and has a replay procedure
- [ ] Cross-service workflows use sagas with idempotent compensations
- [ ] `traceId` propagated through every message
- [ ] Read models marked as derived, rebuildable, with staleness surfaced
