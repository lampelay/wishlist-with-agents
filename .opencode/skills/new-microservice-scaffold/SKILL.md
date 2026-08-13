---
name: new-microservice-scaffold
description: Use when actually creating a new microservice in the repository — scaffolding its directory, contract, config, telemetry, health checks, Dockerfile, manifests, CI wiring, and docs, or when reviewing whether a newly added service is production-ready. Triggers on "создай микросервис", "новый сервис", "scaffold service", "add a service", "service checklist", "готов ли сервис к прод".
---

# Creating a new microservice

Follow these phases in order. Do not start writing handlers before phase 2 is
done — the contract and the one-pager are what make the service reviewable.

## Phase 1: justify and define

1. Confirm the service should exist at all: apply the boundary test in the
   `microservice-architecture` skill. If it fails, propose a module in an
   existing service instead and stop here.
2. Write `docs/architecture/services/<name>.md` (purpose, owns, does NOT own,
   public API, publishes, consumes, SLA, failure mode, owner).
3. If this service introduces a new stack, broker, datastore, or cross-cutting
   choice, write an ADR first.

Naming: `<domain>-service` or just the domain noun, kebab-case, consistent
across the repo, the image name, the k8s namespace/deployment, the metric
`service` label, and the log `service` field. Same string everywhere.

## Phase 2: contract first

1. Create the contract in `/contracts/<name>/` — OpenAPI or proto for sync,
   plus event schemas in `/contracts/events/` for anything it publishes.
2. Get it reviewed against the `api-contracts` checklist before implementing.
3. Generate server stubs and the client SDK from it; wire generation into the
   build so a stale generated client cannot be committed.

## Phase 3: skeleton

Directory layout (adapt names to the chosen stack, keep the shape):

```
services/<name>/
  src/
    domain/         entities, value objects, pure rules — no framework imports
    application/    use cases, orchestration, ports (interfaces)
    adapters/
      http/         controllers/handlers from generated stubs
      messaging/    publishers, consumers
      persistence/  repositories, mappers
    config/         schema-validated env config
    telemetry/      otel + logger bootstrap
  migrations/
  tests/
    unit/
    integration/
    contract/
  Dockerfile
  README.md
```

Dependency direction is inward: adapters → application → domain. The domain
imports nothing from the outer layers and no framework. Enforce with a lint
rule (import boundaries) rather than good intentions.

## Phase 4: cross-cutting wiring (before any business logic)

Do all of this first, because retrofitting it is where services diverge:

1. **Config**: schema-validated env loading, crash on invalid at startup.
2. **Logger**: structured JSON to stdout, with `service`, `version`, `env`,
   `traceId`, and a redaction list.
3. **Telemetry**: OTel tracing + metrics via OTLP; auto-instrument HTTP/gRPC/DB/
   broker; RED metrics on handlers.
4. **Health**: `/health/live`, `/health/ready`, `/health/startup` with correct
   semantics (readiness excludes optional deps).
5. **Error handling**: one global handler producing the house error format with
   `traceId`; no stack traces or SQL in responses.
6. **Graceful shutdown**: SIGTERM → fail readiness → drain → commit offsets →
   close pools → exit, within the grace period.
7. **HTTP clients**: generated clients wrapped with timeout, bounded jittered
   retry (idempotent only), and a circuit breaker per dependency.
8. **Persistence**: connection pool with bounded size and timeouts; migrations
   runner.
9. **Messaging** (if it publishes): outbox table + relay. (If it consumes):
   inbox/dedup, bounded retry, DLQ routing.
10. **Auth**: token validation (signature, issuer, audience, expiry) and its own
    authorization checks — never trusting an upstream header.

A "hello world" that already has all ten is a correct starting point. Business
logic added on top of a skeleton missing them will never get them.

## Phase 5: implement the first use case end to end

Take one thin vertical slice: contract endpoint → use case → domain → repository
→ migration → test at every level. Getting one slice fully done, including
tests and deployment, validates the whole setup before the surface area grows.

## Phase 6: tests

- Unit tests for the domain rules of the slice.
- Integration test with a real DB/broker via Testcontainers, including the
  migration from scratch.
- Contract tests: provider verification, plus a consumer test for each upstream
  it calls.
- If it consumes messages: duplicate-delivery and DLQ tests.

## Phase 7: deployability

1. Multi-stage `Dockerfile`, pinned minimal base, non-root, `.dockerignore`.
2. Local dev: add to compose/Tilt with healthchecks and seeds; verify the
   service can run against stubs of its dependencies.
3. Manifests in `deploy/<name>/`: resources requests/limits, three probes,
   grace period + preStop, PDB, replicas ≥ 2 if user-facing, securityContext,
   NetworkPolicy allowing only documented flows, migration Job.
4. CI: add to the pipeline — lint, unit, integration, contract diff, image build
   and scan, staging deploy, e2e smoke, promotion.
5. Dashboards and alerts from the shared template; SLO defined; runbook written.
6. Register the service in the service catalog / index with its owner.

## Definition of done

A new service is done when all of these are true:

- [ ] One-pager and any needed ADR merged
- [ ] Contract in `/contracts/`, reviewed, clients generated
- [ ] Layered structure with enforced inward dependency direction
- [ ] Config schema-validated, crashes on invalid
- [ ] Structured JSON logs with traceId, secrets redacted
- [ ] OTel traces + RED metrics exported
- [ ] live/ready/startup probes with correct semantics
- [ ] House error format with traceId, nothing internal leaked
- [ ] Graceful shutdown implemented and verified
- [ ] Timeouts, bounded jittered retries, circuit breakers on all outbound calls
- [ ] Outbox for publishing / inbox+DLQ for consuming, if applicable
- [ ] Token validation and its own authorization
- [ ] Owns its schema; migrations versioned, expand/contract safe
- [ ] Unit + integration (Testcontainers) + contract tests green in CI
- [ ] Dockerfile hardened; image tagged by SHA
- [ ] Runs locally in one command against stubs
- [ ] Manifests complete; migration job wired; NetworkPolicy default-deny
- [ ] In CI/CD with contract diff and image scanning gates
- [ ] Dashboard, SLO, alerts, and runbook exist
- [ ] Rollback tested once

Anything unchecked is technical debt with a name — record it in the one-pager
rather than leaving it implicit.

## Related skills

- `microservice-architecture` — should this service exist, and where do its edges lie
- `api-contracts` — the contract itself
- `async-messaging-data` — outbox, consumers, sagas, migrations
- `observability-resilience` — the wiring in phase 4
- `microservice-testing` — phase 6 in depth
- `infra-deployment` — phase 7 in depth
