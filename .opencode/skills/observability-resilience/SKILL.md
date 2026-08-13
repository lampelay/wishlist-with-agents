---
name: observability-resilience
description: Use when adding or reviewing logging, distributed tracing, metrics, health checks, SLOs, alerting, or failure-handling patterns in a microservice — timeouts, retries, circuit breakers, bulkheads, rate limiting, graceful degradation and shutdown. Triggers on "OpenTelemetry", "трейсинг", "correlation id", "structured logging", "Prometheus", "circuit breaker", "retry storm", "timeout", "health check", "SLO", "readiness probe".
---

# Observability and resilience

In a distributed system you cannot debug by reading code. Every service must
be observable from the outside and must fail in a bounded, predictable way.
Both are implemented at service creation, not added after the first incident.

## Correlation: one id through everything

- Propagate W3C `traceparent` on every hop: HTTP header, gRPC metadata,
  message header. Never invent a custom header when the standard exists.
- The edge (gateway/BFF) starts the trace if the client didn't; everything
  downstream continues it.
- The trace id appears in every log line and in every error response body.
- Async hop: copy the trace context into the message envelope so the consumer's
  span links back to the producer's.

Without this, an incident becomes archaeology across N log sets.

## Logging

- **Structured JSON**, one event per line, to stdout. The platform ships them;
  the service does not write files or talk to a log backend directly.
- Required fields on every line: `timestamp`, `level`, `service`, `version`,
  `env`, `traceId`, `spanId`, `message`. Plus `userId`/`tenantId` where
  applicable.
- Levels used consistently: `ERROR` = needs human attention;
  `WARN` = degraded but handled; `INFO` = business-significant events only;
  `DEBUG` = off in production.
- Never log secrets, tokens, full card numbers, passwords, or raw PII. Redact
  at the logger, not at each call site — a redaction allowlist/denylist in the
  logging setup, so a new field cannot leak by accident.
- Log the error **once**, at the boundary that handles it. Logging and
  rethrowing at every level produces duplicate noise around one fault.
- No high-cardinality free text where a field belongs; logs are queried, not read.

## Tracing

- Instrument with OpenTelemetry SDKs; export via OTLP to whatever backend
  (Jaeger/Tempo/vendor). Keep the vendor behind OTLP so it is swappable.
- Auto-instrument inbound/outbound HTTP, gRPC, DB clients, and broker clients.
  Add manual spans only around meaningful domain operations.
- Span attributes: the target service/operation, key business ids (never PII),
  and outcome. Record exceptions on the span and set the span status on failure.
- Sampling: tail-based or parent-based with a low head rate for volume, but
  **always sample errors and slow requests at 100%**.
- A trace must cross the async boundary via message headers, or you lose the
  end-to-end picture exactly where it matters most.

## Metrics

Every service exposes the same core set, so dashboards and alerts are uniform:

- **RED for request handlers**: request Rate, Error rate, Duration histogram —
  labelled by route, method, status class. Use histograms, not averages;
  p99 is the number that matters.
- **Consumer lag / queue depth** for every consumer group and queue.
- **Saturation**: connection pool in-use vs max, thread/event-loop lag, memory,
  goroutines/threads.
- **Business counters** for the few facts the business cares about (orders
  placed, payments failed) — these detect outages that look healthy technically.
- Cardinality discipline: never label a metric with user id, order id, URL with
  ids inlined, or raw error message. Cardinality explosions take down the
  metrics backend, which is exactly when you need it.

## Health checks

Three distinct endpoints, with distinct meanings:

- `/health/live` — the process is not wedged. No dependency checks. Failing it
  means restart me.
- `/health/ready` — this instance can serve traffic: migrations applied,
  caches warm, critical dependencies reachable. Failing it means take me out of
  the load balancer but do not restart me.
- `/health/startup` — slow initialisation finished (long boot, migrations).

Do not check non-critical dependencies in readiness: if a service marks itself
unready because an optional downstream is down, one failure cascades into a
full outage. Report those as degraded via metrics instead.

## SLOs and alerting

- Define an SLO per user-facing journey, not per service: availability and
  latency targets with an error budget.
- Alert on **symptoms** (SLO burn rate, error rate, saturation, queue growth,
  DLQ depth), not on causes (CPU 80%, one pod restarted).
- Every alert must be actionable and must link to a runbook: what it means,
  how to confirm, what to do first, how to escalate. An alert without a runbook
  gets ignored within a month.
- Page only on user-visible impact or imminent budget exhaustion; everything
  else is a ticket.

## Resilience patterns

### Timeouts

- Every outbound call — HTTP, gRPC, DB query, broker publish, lock acquisition —
  has an explicit timeout. There is no acceptable default of "infinite".
- Budget them: if the inbound request has a 2s SLA, the sum of downstream
  timeouts on the critical path must be well under it. Propagate the remaining
  budget (deadline) downstream where the protocol allows (gRPC deadlines,
  a header for HTTP) so nobody works on an already-abandoned request.

### Retries

- Retry only idempotent operations, only on transient failures (timeout,
  connection reset, 429, 502/503/504).
- Exponential backoff **with jitter**, a small bounded attempt count (2–3), and
  respect for `Retry-After`.
- Retry at **one** layer only. Retries nested at three layers multiply into a
  16x traffic amplification against an already-struggling dependency.
- Combine with a circuit breaker so retries stop when the dependency is clearly
  down.

### Circuit breaker

Per dependency: after a failure-rate threshold within a window, open the
circuit and fail fast for a cooldown; then half-open with a trickle of probes;
close on success. Define the fallback for the open state explicitly — cached
value, degraded response, queued for later, or a clean error. "Open circuit
with no fallback" is only acceptable if the feature genuinely cannot degrade.

### Bulkheads and load shedding

- Separate connection pools / worker pools per dependency so one slow
  downstream cannot consume every worker.
- Bound every queue and pool; unbounded queues convert a latency problem into
  an out-of-memory crash.
- Shed load deliberately when saturated: return 429/503 fast with `Retry-After`
  rather than accepting work you cannot finish. Prioritise: drop background and
  bulk traffic before user-facing traffic.
- Rate limit per client/tenant at the edge to contain a single noisy consumer.

### Graceful shutdown

On SIGTERM: fail readiness immediately, stop accepting new work, finish
in-flight requests within a bounded drain period, stop consuming from the
broker after committing current offsets, close pools, then exit. The drain
period must be shorter than the orchestrator's termination grace period.

### Fallbacks and degradation

Decide per feature, in the service one-pager, what "degraded" means: stale
cache, partial page, disabled non-essential feature. A system that only has
"fully up" and "fully down" has no resilience, only luck.

## Review checklist

- [ ] `traceparent` propagated over HTTP, gRPC, and message headers
- [ ] Structured JSON logs to stdout with traceId and no secrets/PII
- [ ] Errors logged once, at the handling boundary
- [ ] OTel traces exported via OTLP; errors and slow requests always sampled
- [ ] RED metrics, consumer lag, saturation, and key business counters exposed
- [ ] No unbounded-cardinality metric labels
- [ ] Separate live/ready/startup probes; readiness excludes optional deps
- [ ] SLOs defined per journey; alerts on symptoms with runbook links
- [ ] Explicit timeout on every outbound call, with a propagated deadline budget
- [ ] Retries: idempotent only, jittered backoff, bounded, single layer
- [ ] Circuit breaker per dependency with a defined fallback
- [ ] Bounded pools/queues, load shedding, per-tenant rate limits
- [ ] Graceful shutdown drains within the orchestrator's grace period
