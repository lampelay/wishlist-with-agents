# syntax=docker/dockerfile:1.7
#
# Identity service Dockerfile.
#
# Produces three runtime targets from the same builder:
#   * server         — HTTP API (cmd/server)
#   * outbox-relay   — outbox → broker relay (cmd/outbox-relay)
#   * migrate        — one-shot SQL migration CLI (cmd/migrate)
#
# Build context is the `services/identity/` directory (see compose).
# Builder is pinned by digest; runtime is distroless-equivalent alpine.
# The process runs as a non-root user with a read-only root filesystem.
#
# NOTE on base image: ADR 0002 picks `distroless/static` for production.
# The compose-only base here is `alpine:3.20` (pinned by digest) because
# the relay and server binaries are statically linked but the
# healthcheck in compose uses `wget`, which alpine provides and
# distroless does not. Track distroless migration in the slice-3
# hardening follow-up.

ARG GO_TAG=1.22-alpine
ARG ALPINE_TAG=3.20
ARG GO_DIGEST=sha256:1699c10032ca2582ec89a24a1312d986a3f094aed3d5c1147b19880afe40e052
ARG ALPINE_DIGEST=sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc

# ----- builder --------------------------------------------------------------
FROM docker.io/library/golang:${GO_TAG}@${GO_DIGEST} AS builder

# Build flags:
#   -trimpath     strips local filesystem paths from the binary
#   -ldflags=-s -w  drops the symbol table and DWARF info
#   CGO_ENABLED=0 produces a static binary; alpine runtime can still
#                 execute it via the linux/vdso. Required for distroless
#                 parity later.
ENV CGO_ENABLED=0 GOOS=linux GOFLAGS=-trimpath

WORKDIR /src

# Cache modules: copy manifests first, fetch, then copy source.
COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download

COPY . .

# Build all three binaries. Tag matches the cmd subdirectory name.
# The `migrate` target is the one-shot CLI used by compose to apply
# SQL migrations before the API server starts; it reads db/migrations
# from the same directory baked into the runtime image.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/server        ./cmd/server && \
    go build -trimpath -ldflags="-s -w" -o /out/outbox-relay  ./cmd/outbox-relay && \
    go build -trimpath -ldflags="-s -w" -o /out/migrate       ./cmd/migrate

# ----- runtime base ---------------------------------------------------------
# Shared between targets: non-root user, /tmp writable for the process,
# tini as PID 1 for proper SIGTERM forwarding (graceful shutdown).
FROM docker.io/library/alpine:${ALPINE_TAG}@${ALPINE_DIGEST} AS runtime-base

RUN apk add --no-cache wget ca-certificates tzdata tini && \
    addgroup -S -g 10001 app && \
    adduser  -S -u 10001 -G app -h /var/empty -s /sbin/nologin app && \
    mkdir -p /var/empty /tmp && \
    chown -R app:app /var/empty /tmp

ENV PATH=/usr/local/bin:/usr/bin:/bin \
    HOME=/var/empty \
    TMPDIR=/tmp \
    GIN_MODE=release

# Default ports (overridden via env at runtime; baked only for docs/healthcheck).
EXPOSE 8080

# ----- server ---------------------------------------------------------------
FROM runtime-base AS server

COPY --from=builder --chown=app:app /out/server /usr/local/bin/server

USER 10001:10001
WORKDIR /var/empty

HEALTHCHECK --interval=10s --timeout=3s --start-period=15s --retries=5 \
    CMD wget -qO- "http://127.0.0.1:${HTTP_PORT:-8080}/readyz" || exit 1

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/usr/local/bin/server"]

# ----- outbox-relay ---------------------------------------------------------
FROM runtime-base AS outbox-relay

COPY --from=builder --chown=app:app /out/outbox-relay /usr/local/bin/outbox-relay

USER 10001:10001
WORKDIR /var/empty

# The relay is a long-running worker, not an HTTP server.
# A wget-based HTTP healthcheck does not apply; readiness is observed
# via RED metrics + log lines ("outbox batch flushed" at INFO).
# We expose no port and run no HEALTHCHECK. Compose will gate it via
# dependency ordering and a future operational probe (k8s exec probe
# or a metrics-side check) — see follow-ups.

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/usr/local/bin/outbox-relay"]

# ----- migrate --------------------------------------------------------------
# One-shot CLI that applies SQL migrations from /var/empty/db/migrations.
# The cmd/migrate binary reads DATABASE_URL from the environment and
# defaults -dir to db/migrations (relative to its working directory);
# we pin it explicitly to make the contract obvious in `docker inspect`.
FROM runtime-base AS migrate

COPY --from=builder --chown=app:app /out/migrate /usr/local/bin/migrate
COPY --from=builder --chown=app:app db/migrations /var/empty/db/migrations

USER 10001:10001
WORKDIR /var/empty

# The migrate process is a CLI: no HTTP listener, no HEALTHCHECK.
# Compose runs it once via `profiles: ["migrate"]` and gates the
# server on depends_on.condition=service_completed_successfully.
# Default cmd is `up`; compose can override with -cmd=down etc.

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/usr/local/bin/migrate", "-dir", "/var/empty/db/migrations", "-cmd", "up"]
