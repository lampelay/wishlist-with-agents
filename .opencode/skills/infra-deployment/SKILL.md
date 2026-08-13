---
name: infra-deployment
description: Use when working on containerization, local development environments, Kubernetes manifests, CI/CD pipelines, configuration and secrets, or release/rollback strategy for microservices. Triggers on "Dockerfile", "docker-compose", "Kubernetes", "k8s", "Helm", "kustomize", "CI/CD", "GitHub Actions", "деплой", "rollback", "canary", "blue-green", "secrets", "12-factor".
---

# Infrastructure and deployment

Every service is built, configured, and deployed the same way. Uniformity here
is what makes N services operable by a small team.

## Configuration and secrets

- **Config comes from the environment**, never from files baked into the image
  and never branched on a hardcoded env name in code.
- Validate the full config at startup against a schema and **crash immediately**
  on anything missing or malformed. A service that boots with a missing config
  and fails at 3am on the first request is worse than one that never boots.
- One image, all environments. Differences live only in env vars and mounted
  secrets. Never build a `prod` image variant.
- Secrets come from a secret manager (Vault, cloud KMS/secret store, sealed
  secrets) injected as env vars or mounted files. Never in git, never in the
  image, never in CI logs, never in plain k8s Secrets as the only protection.
- Rotation must not require a code change. Read secrets at startup (and support
  reload where the secret is long-lived).
- Feature flags for behaviour that must change without a deploy; keep them
  short-lived and delete them after rollout, or they become permanent branches.

## Containers

Requirements for every service image:

- **Multi-stage build**: build/test deps in the builder, only the runtime
  artifact in the final stage.
- Minimal, pinned base image (distroless/alpine/slim, pinned by digest or exact
  tag). No `latest`.
- **Non-root user**, read-only root filesystem where feasible, no shell in the
  final image if avoidable.
- Layer order for cache: dependency manifests copied and installed before the
  source is copied, so a code change doesn't reinstall the world.
- `.dockerignore` excluding `.git`, tests, local env files, build caches.
- One process per container; the process handles SIGTERM itself (or uses an
  init) so shutdown is graceful and zombies aren't left behind.
- Image is immutable and tagged by commit SHA. `latest` is never deployed.
- Scan images for CVEs in CI and fail on high/critical with a documented
  exception process.

## Local development

Local dev must be one command. Target: clone → one command → working system.

- `docker compose` (or a devcontainer/Tilt/Skaffold setup) brings up
  infrastructure (DB, broker, cache, otel collector) plus the services.
- Healthchecks and `depends_on: condition: service_healthy` so startup order is
  deterministic instead of racing.
- Hot reload / bind mounts for the service being worked on; prebuilt images for
  the ones you're not.
- Deterministic seed data script, idempotent and rerunnable.
- Fixed ports documented in the README, plus a local telemetry UI (Jaeger, and
  a log view) — developers must be able to see traces locally, or they won't
  instrument anything.
- A developer must be able to run **one** service against stubs of the others.
  Requiring the whole system to work on one service is a productivity tax and
  an architecture smell.

## Kubernetes

Per-service manifest essentials:

- `resources.requests` and `limits` set for CPU and memory. Missing requests
  make the scheduler guess; missing memory limits let one leak evict neighbours.
- All three probes wired: `startupProbe`, `livenessProbe` (no dependency
  checks), `readinessProbe`.
- `terminationGracePeriodSeconds` longer than the app's drain timeout, and a
  `preStop` sleep so the load balancer deregisters before the process stops.
- `PodDisruptionBudget` and `replicas >= 2` for anything user-facing;
  `topologySpreadConstraints` to avoid a single-node outage taking a service down.
- `securityContext`: non-root, no privilege escalation, drop capabilities,
  read-only root fs.
- HPA on a meaningful signal (RPS, queue depth/consumer lag) rather than CPU
  alone where CPU is not the bottleneck.
- NetworkPolicies: default deny, then allow only the flows the architecture
  documents. This is what stops "temporary" cross-service DB access.
- Migrations run as a Job or init container before the new version serves, and
  must be safe against the still-running old version (see the async/data skill).

Templating: `kustomize` for straightforward base+overlays; Helm when you need
real parameterisation or you're publishing charts. Pick one for the whole
system. Never maintain per-environment copy-pasted YAML.

## CI/CD

Pipeline stages, in order, failing fast:

1. Lint + typecheck + format check
2. Unit tests
3. Build image (cached), tag with commit SHA
4. Integration + contract tests (Testcontainers)
5. Contract compatibility diff — fail on breaking changes to a released version
6. Image vulnerability + secret scan
7. Push image to registry
8. Deploy to staging automatically; run e2e smoke
9. `can-i-deploy` check against deployed consumer versions
10. Promote the **same image** to production (manual approval or automated)

Rules:

- Build once, promote the same artifact. Never rebuild per environment.
- The pipeline is the only path to production; no manual `kubectl apply` to
  prod outside a documented break-glass procedure that gets reconciled after.
- In a monorepo, detect affected services and build only those, but keep the
  contract diff step global — a contract change affects consumers you didn't
  touch.
- Pipeline definitions and manifests are reviewed like application code.
- Deploy metadata (commit SHA, version) is exposed by the service at runtime and
  attached to logs/traces, so you always know what is actually running.

## Release strategy

- **Rolling** is the default: cheap and sufficient when every change is
  backward compatible.
- **Canary** for risky changes: a small traffic slice, automated comparison of
  error rate and latency against baseline, automatic rollback on regression.
- **Blue-green** when you need instant switchover and can afford double capacity.
- Rollback must be a single, tested command and must be **practised**, not
  theoretical. Rehearse it.
- Non-rollbackable changes (a dropped column, a consumed migration) are
  identified in review and split into reversible steps. Any deploy that cannot
  be rolled back needs explicit sign-off.
- Decouple deploy from release: ship dark behind a flag, then enable.
- Every deploy is annotated in dashboards so an incident can be correlated with
  it in seconds.

## Review checklist

- [ ] Config from env only, schema-validated, crash on invalid at startup
- [ ] Secrets from a secret manager; nothing sensitive in git, image, or logs
- [ ] Multi-stage Dockerfile, pinned minimal base, non-root, `.dockerignore`
- [ ] Image tagged by commit SHA and immutable; `latest` never deployed
- [ ] Local dev is one command, with seeds, healthchecks, and local tracing
- [ ] One service can run against stubs of the rest
- [ ] Resource requests/limits, all three probes, grace period + preStop
- [ ] PDB, multiple replicas, spread constraints for user-facing services
- [ ] Default-deny NetworkPolicies matching the documented flows
- [ ] Migrations run as a job and are safe against the previous version
- [ ] One templating tool; no copy-pasted per-env YAML
- [ ] Build once, promote the same image; pipeline is the only path to prod
- [ ] Contract diff and image scanning gate the pipeline
- [ ] Rollback is one tested command; non-rollbackable changes flagged in review
