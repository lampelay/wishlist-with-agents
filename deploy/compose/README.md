# Local development stack

`docker compose` brings up the wishlist backend for local development.
The whole stack starts with **one command**; infrastructure is shared
across services, and the services themselves are added as the
implementer ships them.

## Prerequisites

- Docker Engine 24+ with the Compose plugin (`docker compose version`).
- `wget` is **not** required on the host; healthchecks run inside the
  containers (alpine ships `wget`).
- ~2 GB of free RAM (Redpanda is configured with 512 MB; Postgres and
  Redis are minimal).

## Bring up the stack

```sh
cp .env.example .env          # edit if you need to; defaults are sane
docker compose up -d          # full stack
```

After `~15s` Postgres, Redis and Redpanda reach the `healthy` state.
The `identity-*` and `bff` services build from `../../services/<name>`
and will not start until the implementer populates those trees. See
**Slice-1 status** below.

### Bring up only infrastructure

```sh
docker compose up -d postgres redis redpanda
```

Useful when you are developing a single service against a stub or when
the upstream service has not yet shipped.

### Run database migrations on demand

Migrations are deliberately a **profile-gated one-shot**. They run
against Postgres, exit, and never start a long-running process.

```sh
docker compose --profile migrate run --rm identity-migrate
```

(Substitute `--rm` so the container is removed after the run.)

## Inspect

```sh
docker compose ps                # table of services + health
docker compose logs -f           # follow everything
docker compose logs -f identity-server
docker compose logs -f redpanda
```

Service ports on the host:

| Service | Port | Notes |
| --- | --- | --- |
| Postgres | `127.0.0.1:5432` | user=`identity`, db=`identity` |
| Redis    | `127.0.0.1:6379` | no password (dev only) |
| Redpanda | `127.0.0.1:9092` (Kafka), `127.0.0.1:8082` (HTTP) | `rpk` is inside the container |
| Identity (when built) | `127.0.0.1:8080` | `/healthz`, `/readyz`, `/startupz` |
| BFF (when built) | `127.0.0.1:3000` | Next.js dev server |

All ports bind to `127.0.0.1` so the stack is not exposed to the LAN
without an explicit `docker compose.yml` edit.

## Reset (destructive)

```sh
docker compose down -v           # stop + remove containers AND volumes
```

This wipes Postgres data, Redis snapshots and Redpanda logs. Use it
when you change schemas, want to reprovision Redpanda topics, or the
local state has drifted.

## Slice-1 status

This slice ships:

- Three hardened, digest-pinned Dockerfiles (`identity`, `outbox-relay`,
  `bff`) with multi-stage builds, non-root users, `tini` as PID 1 and
  healthchecks on the HTTP services.
- The full local infrastructure stack.
- Compose wiring with `condition: service_healthy` gates.

It does **not** ship:

- The `services/identity/` source tree (implementer slice). Until it
  lands, `identity-server`, `identity-outbox-relay` and
  `identity-migrate` fail to build and stay in the `exited` state. The
  infrastructure stays healthy and is fully usable. This is documented
  in the slice plan.
- The `services/bff/` source tree (bff-frontend slice). Until it
  lands, `bff` fails to build. Same caveats as above.
- k8s manifests, prod CI, the OTel collector, and any secrets manager.
  Those are slices 2/3 in the platform roadmap.

## Conventions

- `.env` is git-ignored. `.env.example` documents the full key list with
  dev defaults.
- Healthcheck paths follow the OpenAPI contracts:
  identity uses `/healthz`, `/readyz`, `/startupz`; the BFF uses
  `/api/health` (added by the bff-frontend slice).
- Secrets never appear in `docker-compose.yml` directly — only `${VAR}`
  references resolved from `.env`.
