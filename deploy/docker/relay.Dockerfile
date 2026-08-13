# syntax=docker/dockerfile:1.7
#
# Outbox-relay Dockerfile.
#
# The relay is a long-running worker shipped by the identity service.
# It reads from the identity `outbox` table and publishes to the
# `identity.events.v1` topic on Redpanda (see ADR 0003).
#
# This file is the single-target equivalent of the `outbox-relay`
# stage in `identity.Dockerfile`. Both must produce the same binary.
# Compose uses this target by default because the relay image does not
# need the HTTP server and stays smaller / clearer in `docker ps`.
#
# It is NOT a separate runtime — same builder, same runtime base.

ARG GO_TAG=1.22-alpine
ARG ALPINE_TAG=3.20
ARG GO_DIGEST=sha256:1699c10032ca2582ec89a24a1312d986a3f094aed3d5c1147b19880afe40e052
ARG ALPINE_DIGEST=sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc

FROM docker.io/library/golang:${GO_TAG}@${GO_DIGEST} AS builder

ENV CGO_ENABLED=0 GOOS=linux GOFLAGS=-trimpath

WORKDIR /src

COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/outbox-relay ./cmd/outbox-relay

FROM docker.io/library/alpine:${ALPINE_TAG}@${ALPINE_DIGEST} AS runner

RUN apk add --no-cache ca-certificates tzdata tini && \
    addgroup -S -g 10002 relay && \
    adduser  -S -u 10002 -G relay -h /var/empty -s /sbin/nologin relay && \
    mkdir -p /var/empty /tmp && \
    chown -R relay:relay /var/empty /tmp

ENV PATH=/usr/local/bin:/usr/bin:/bin \
    HOME=/var/empty \
    TMPDIR=/tmp

COPY --from=builder --chown=relay:relay /out/outbox-relay /usr/local/bin/outbox-relay

USER 10002:10002
WORKDIR /var/empty

# No HTTP port: the relay is a worker. Liveness is observed via RED
# metrics + heartbeat logs ("outbox batch flushed" at INFO). Compose
# will not define a HEALTHCHECK for this service; k8s uses an exec
# probe (`pgrep outbox-relay`) in slice-3 hardening.

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/usr/local/bin/outbox-relay"]
