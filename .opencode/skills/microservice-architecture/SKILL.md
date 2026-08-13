---
name: microservice-architecture
description: Use when designing or reviewing the overall shape of a microservice system for the web — deciding service boundaries, splitting a monolith, choosing the tech stack, laying out a monorepo/polyrepo, or judging whether a proposed service should exist at all. Triggers on "новый микросервис", "разбить монолит", "границы сервисов", "bounded context", "service decomposition", "какой стек выбрать", "distributed monolith".
---

# Microservice architecture: boundaries and stack

This skill is stack-agnostic. It decides *whether* and *how* to split, and
*which* stack to commit to, before any code is written.

## Step 0: challenge the premise

Microservices are a cost paid for organizational and operational
independence, not for code cleanliness. Before designing services, state
explicitly which of these justifies the split:

- Independent deploy cadence between parts of the system
- Independent scaling profile (one part is 100x the traffic of another)
- Independent team ownership (different teams, different release trains)
- Hard isolation requirement (compliance, blast radius, different SLA)
- Genuinely different runtime needs (ML inference vs CRUD)

If none of these hold, recommend a **modular monolith** with enforced module
boundaries and say so plainly. A modular monolith with clean seams can be
split later; a premature microservice mesh cannot be merged back cheaply.

Record the answer in `docs/architecture/decisions/` as an ADR (see below).

## Step 1: find boundaries from the domain, never from layers

Correct boundary candidates:

- A **bounded context**: a set of terms whose meaning is stable inside it and
  changes at the edge ("Order" in Checkout ≠ "Order" in Fulfilment).
- A cluster of data that changes together in a single transaction.
- A unit of work owned by one team.

Wrong boundary candidates (reject these):

- Technical layers: `api-service`, `business-logic-service`, `db-service`.
- Entities one-to-one: `user-service`, `address-service`, `email-service`.
  Entity-per-service produces chatty coupling and distributed joins.
- Utility splits: `validation-service`, `mapper-service`.

Boundary smell test — a boundary is wrong if:

- A typical user-facing operation needs synchronous calls to 3+ services.
- Two services must be deployed together to ship one feature, repeatedly.
- One service cannot be understood or tested without another's database.
- A single write must span two services' data atomically.

If any of these appear, merge the services back.

## Step 2: define each service on one page

For every service, fill this in before coding. Store as
`docs/architecture/services/<service>.md`.

```markdown
# <service-name>

Purpose: one sentence, in domain language.
Owns (data): the tables/collections it is the sole writer of.
Does NOT own: data it only reads via API/events, with the owning service named.
Public API: sync endpoints it exposes (link to the contract file).
Publishes: domain events it emits (link to schemas).
Consumes: events/APIs it depends on, and what happens if each is unavailable.
SLA: expected p99 latency, availability target.
Failure mode: what degrades, and what still works, when this service is down.
Owner: team / person.
```

The "does NOT own" and "failure mode" lines are the ones that catch bad
designs. Fill them honestly.

## Step 3: sync vs async between services

Default to **async events** for propagating facts, **sync calls** only for
queries the caller cannot proceed without.

| Need                                  | Use                                       |
| ------------------------------------- | ----------------------------------------- |
| "X happened" for others to react to   | Event on a broker (fire-and-forget)       |
| Caller needs an answer now to respond | Sync request/response (HTTP or gRPC)      |
| Multi-service write consistency       | Saga with compensations, never 2PC        |
| Read data owned elsewhere, hot path   | Local read model built from events        |
| Read data owned elsewhere, cold path  | Sync call with timeout + fallback         |

Hard rule: **no shared database between services.** No service reads another
service's tables directly, ever — not even read-only, not even "temporarily".
If a service needs data it doesn't own, it gets it via API or by projecting
events into its own store.

Depth rule: a synchronous call chain deeper than 2 hops on a user-facing path
is a design defect. Flatten it with events or by moving the data.

## Step 4: choose the stack (when not yet chosen)

Decide once, per system, and write it as an ADR. Selection criteria in
priority order:

1. **Team fluency.** The language the team debugs fastest at 3am wins over any
   benchmark.
2. **Ecosystem for the actual problem** — presence of mature clients for the
   chosen broker, DB, OTel SDK, and contract tooling.
3. **Operational footprint** — cold start, memory per instance, container size,
   if running many small services.
4. **Typed contract tooling** — how well the stack generates clients/servers
   from OpenAPI or protobuf.

Reasonable defaults if the team has no strong preference, with the tradeoff:

| Stack                     | Good when                                                 | Watch out for                                        |
| ------------------------- | --------------------------------------------------------- | ---------------------------------------------------- |
| TypeScript (NestJS/Fastify) | Full-stack TS team, shared types with the web frontend    | CPU-bound work, memory per instance                  |
| Go                        | Many small services, tight resource budget, gRPC-heavy    | More hand-written boilerplate, thinner ORM story     |
| Java/Kotlin (Spring Boot) | Large enterprise domain, strong JVM ops, Kafka-heavy      | Startup time and memory unless using native builds   |
| Python (FastAPI)          | ML/data adjacency, fast iteration                         | Runtime typing, concurrency ceilings on hot paths    |

Do not mix more than two runtimes without a written reason — every extra
runtime multiplies CI, base images, OTel wiring, and on-call knowledge.

Cross-cutting choices to fix at the same time: broker, primary datastore per
service, contract format (OpenAPI vs protobuf), tracing/metrics stack,
container orchestration, CI runner. Defer nothing that all services must
share.

## Step 5: repository layout

**Monorepo** is the default for a single team or a small org: atomic
cross-service changes, one CI config, shared contracts in-tree, one dependency
graph. Layout:

```
/services/<name>/          one deployable per directory
/libs/                     shared internal libraries (keep few and thin)
/contracts/                OpenAPI / proto — source of truth for APIs & events
/deploy/                   Dockerfiles, compose, k8s manifests, charts
/docs/architecture/        ADRs + per-service one-pagers
```

**Polyrepo** when services are owned by separate teams with separate release
trains and separate compliance boundaries. Then contracts must live in their
own versioned repo/registry, published as artifacts.

Shared-library warning: a shared library used by every service becomes a
distributed coupling point — changing it forces a fleet-wide redeploy. Allow
shared libs only for: generated contract clients, telemetry bootstrap, and
pure utilities with no domain logic. Never share domain models or DB access
code.

## Step 6: record decisions as ADRs

Every non-obvious choice gets a short ADR in
`docs/architecture/decisions/NNNN-title.md`:

```markdown
# NNNN. <decision>

Date: YYYY-MM-DD
Status: proposed | accepted | superseded by NNNN

## Context
What forced a decision. Constraints and non-negotiables.

## Decision
What we chose, in one paragraph.

## Consequences
What becomes easy. What becomes hard. What we now have to monitor.

## Alternatives considered
Each with the reason it lost.
```

Write the ADR before writing the code it governs.

## Review checklist

Before accepting an architecture proposal, verify:

- [ ] The split is justified by deploy/scale/ownership/isolation, not aesthetics
- [ ] Every service has a one-pager with "owns", "does not own", "failure mode"
- [ ] No shared database or cross-service table access
- [ ] No user-facing path with a sync chain deeper than 2 hops
- [ ] Every cross-service write that must be consistent uses a saga, not 2PC
- [ ] Contract format, broker, and telemetry stack chosen once for all services
- [ ] Shared libraries contain no domain logic
- [ ] ADRs exist for stack, repo layout, broker, and consistency strategy

## Related skills

- `api-contracts` — designing and versioning the sync contracts
- `async-messaging-data` — events, sagas, outbox, per-service data
- `new-microservice-scaffold` — the concrete steps to add a service
