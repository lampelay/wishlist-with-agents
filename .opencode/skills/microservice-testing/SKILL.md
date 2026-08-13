---
name: microservice-testing
description: Use when writing or reviewing tests for a microservice system — choosing the right test level, unit vs integration vs contract vs end-to-end, Testcontainers for real databases and brokers, consumer-driven contract tests (Pact), testing idempotent consumers and sagas, flaky test triage, or CI test strategy. Triggers on "contract test", "Pact", "Testcontainers", "интеграционные тесты", "e2e", "test pyramid", "flaky test", "как тестировать сагу".
---

# Testing microservices

The goal is confidence per unit of time. In a distributed system, end-to-end
tests are the slowest, flakiest, and least specific way to get it — so the
strategy pushes coverage down to fast, isolated levels and uses contracts to
cover the seams.

## Test levels and what each is for

| Level                  | Scope                                        | Speed  | Use it for                                        |
| ---------------------- | -------------------------------------------- | ------ | ------------------------------------------------- |
| Unit                   | One module, no I/O                           | ms     | Domain logic, invariants, edge cases, calculations |
| Integration (component)| One service + its real DB/broker, deps mocked | s      | Persistence, migrations, handlers, consumers      |
| Contract               | Producer↔consumer compatibility, no both-up  | s      | Every cross-service boundary                      |
| End-to-end             | A few real services on a critical journey    | min    | 3–8 smoke journeys, nothing more                  |

Proportions to aim for: many unit, a solid layer of integration, a contract
test for every boundary, a handful of e2e. If e2e is the only thing catching
bugs, the lower levels are wrong.

## Unit tests

- Test the domain layer with no framework, no DB, no clock, no network.
  Inject time and id generation so results are deterministic.
- Test behaviour and invariants, not method-by-method structure. A test that
  breaks on every refactor while behaviour is unchanged is a liability.
- No mocks of value objects or of your own pure functions. Mock only at
  process boundaries.
- Names state the rule: `rejects_payment_when_order_already_paid`.

## Integration tests: real infrastructure, faked neighbours

- Use **Testcontainers** (or an equivalent) to run the real database, real
  broker, real cache. In-memory substitutes (H2 instead of Postgres, an
  in-process queue instead of Kafka) hide exactly the bugs this level exists
  to catch: SQL dialect, constraints, transaction semantics, partitioning.
- Run migrations from scratch in the test to verify them; then also test the
  previous-version → new-version path for anything non-trivial.
- Isolate state per test (fresh schema, truncate, or unique tenant/key).
  Never let tests depend on execution order or on leftovers.
- **Other services are never started here.** They are stubbed from their
  contract (see below).
- Cover the things unit tests cannot: unique-constraint-based idempotency,
  optimistic locking conflicts, outbox insert-in-transaction, consumer
  offset/ack behaviour, timeout and retry configuration.

## Contract tests: the load-bearing level

Contract tests replace "spin everything up and hope". Two directions, both
required:

**Consumer side** — the consumer declares what it needs and tests against a
stub built from that expectation (Pact, or a stub generated from the OpenAPI/
proto contract). This proves the consumer works against the agreed shape and
produces the expectation artifact.

**Provider side** — the provider verifies it satisfies every consumer's
expectations, or at minimum validates its real responses against its published
schema, in its own CI.

Rules:

- Every synchronous dependency between services has a contract test.
- Every event has a schema-compatibility check on the producer, and a
  consumer test that deserialises a canonical sample of the current schema.
- Contract verification runs in CI on any change to a contract file, and
  blocks the merge on incompatibility.
- Contract tests assert **shape and semantics of the boundary**, not the
  provider's business logic — that belongs to the provider's own tests.

## End-to-end tests

- Cover only the journeys whose failure means the business stops: sign up,
  place order, pay, core read path. Cap the count; every addition must displace
  something or justify its runtime.
- Run against a deployed environment (or an ephemeral one) with real service
  instances, seeded deterministically, with external third parties stubbed.
- Assert user-visible outcomes and terminal states, not intermediate internals.
- Handle async explicitly: poll with a timeout for the expected end state.
  Never `sleep(n)` — that is the primary source of flakes.
- A flaky e2e test is deleted or fixed within one sprint. Tolerated flakiness
  trains everyone to ignore red builds.

## Testing async and distributed behaviour specifically

These are the failure modes that only exist in distributed systems, and each
needs an explicit test:

- **Duplicate delivery**: deliver the same message twice; assert exactly one
  effect.
- **Out-of-order delivery**: deliver events in reverse; assert the handler
  either converges or rejects safely.
- **Consumer crash mid-processing**: kill after the side effect but before ack;
  assert redelivery does not double-apply.
- **Outbox relay**: state change committed, relay not yet run — assert the
  event is eventually published exactly once observably.
- **Saga happy path and every compensation path**: force each step to fail and
  assert the compensations run and the saga reaches a terminal state.
- **Saga timeout**: let a step expire; assert the timeout branch executes.
- **Dependency down**: stub the upstream as unavailable; assert the timeout,
  circuit breaker, and fallback behave as documented.
- **DLQ routing**: send a poison message; assert it lands in the DLQ with
  context and does not block the partition.

Use fake clocks and controllable stubs to make these deterministic — they are
worthless if flaky.

## CI strategy

- Pull request: unit + integration + contract, in parallel, with a target of
  well under 10 minutes. This gate must be trustworthy enough to merge on.
- Post-merge / pre-deploy: contract verification against the deployed provider
  versions, then e2e smoke on the deployed environment.
- Deployment gate: can-i-deploy style check (the provider version satisfies all
  currently deployed consumers) before promoting to production.
- Fail the build on breaking contract diffs, not just on failing assertions.
- Quarantine flaky tests in a visible list with an owner and a deadline; never
  by silently disabling them.

## Anti-patterns to reject in review

- Starting five services in Docker Compose to test one service's logic.
- Mocking the database with an in-memory dialect and calling it an integration test.
- Shared mutable test environment where two pipelines corrupt each other's data.
- `sleep` for async waits.
- Asserting on log output as the primary assertion.
- One giant e2e suite as the only safety net.
- Contract tests written by the provider on the provider's own assumptions,
  with no consumer input.

## Review checklist

- [ ] Domain logic covered by fast unit tests with injected time/ids
- [ ] Integration tests use real DB/broker via Testcontainers
- [ ] Migrations tested from scratch and from the previous version
- [ ] Every sync boundary has consumer- and provider-side contract tests
- [ ] Every event schema has a compatibility check and a consumer sample test
- [ ] Duplicate, out-of-order, and crash-redelivery cases explicitly tested
- [ ] Every saga compensation and timeout path tested
- [ ] Timeout / breaker / fallback behaviour tested with a failing stub
- [ ] DLQ routing tested with a poison message
- [ ] e2e limited to critical journeys, no sleeps, deterministic seeding
- [ ] PR pipeline under ~10 minutes and trusted as a merge gate
