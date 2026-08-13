# syntax=docker/dockerfile:1.7
#
# BFF (Next.js) Dockerfile.
#
# Build context: `services/bff/`.
# Output uses Next.js `output: "standalone"` (configured in
# services/bff/next.config.{js,ts}) so the runtime image only needs
# the .next/standalone tree and static assets.
#
# Dev workflow:
#   docker compose runs `pnpm dev` against the host source via a bind
#   mount. This Dockerfile is the production-shape artifact used by
#   `pnpm build`. Compose references it via the `bff-build` target
#   when the implementer wants to test the prod image locally.
#
# Base images:
#   builder  — node:22-alpine (pinned digest) for pnpm install + next build
#   runner   — alpine:3.20 (pinned digest), non-root, tini for SIGTERM
#
# The runner keeps the dev server shape minimal; it is NOT distroless
# because Next.js standalone still relies on libc-compat dynamic loader
# behavior. See follow-ups for the distroless migration.

ARG NODE_TAG=22-alpine
ARG ALPINE_TAG=3.20
ARG NODE_DIGEST=sha256:c610fcdfb1d5b4740dd70c284ed3cb16bb857e0f7166196e36a5501df7a3aa32
ARG ALPINE_DIGEST=sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc

# ----- deps -----------------------------------------------------------------
# Separate stage so pnpm install is cached independent of source changes.
FROM docker.io/library/node:${NODE_TAG}@${NODE_DIGEST} AS deps

WORKDIR /src

# Corepack ships with the node image; pin pnpm via packageManager.
COPY package.json pnpm-lock.yaml* .npmrc* ./
RUN corepack enable && \
    corepack prepare pnpm@latest --activate && \
    pnpm install --frozen-lockfile --prod=false

# ----- builder --------------------------------------------------------------
FROM docker.io/library/node:${NODE_TAG}@${NODE_DIGEST} AS builder

WORKDIR /src

ENV NEXT_TELEMETRY_DISABLED=1 \
    NODE_ENV=production

COPY --from=deps /src/node_modules ./node_modules
COPY . .

RUN corepack enable && \
    pnpm build

# ----- runner ---------------------------------------------------------------
FROM docker.io/library/alpine:${ALPINE_TAG}@${ALPINE_DIGEST} AS runner

RUN apk add --no-cache wget ca-certificates tzdata tini && \
    addgroup -S -g 10010 bff && \
    adduser  -S -u 10010 -G bff -h /var/empty -s /sbin/nologin bff && \
    mkdir -p /app/public /tmp && \
    chown -R bff:bff /app /tmp

ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    PORT=3000 \
    HOSTNAME=0.0.0.0 \
    PATH=/usr/local/bin:/usr/bin:/bin \
    HOME=/var/empty \
    TMPDIR=/tmp

WORKDIR /app

# Standalone bundle.
COPY --from=builder --chown=bff:bff /src/.next/standalone ./
# Static assets not bundled by standalone.
COPY --from=builder --chown=bff:bff /src/.next/static    ./.next/static
COPY --from=builder --chown=bff:bff /src/public          ./public

EXPOSE 3000

USER 10010:10010

HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=5 \
    CMD wget -qO- "http://127.0.0.1:${PORT:-3000}/api/health" || exit 1

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["node", "server.js"]
