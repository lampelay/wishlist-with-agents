# Integration tests — slice 1

This directory holds the **Testcontainers-backed integration suite** for
`services/identity`. The unit suite is co-located with the packages it
tests (`internal/**/*_test.go`) and runs on plain `go test ./...`.

The integration suite sits behind a Go build tag, so plain
`go test ./...` (CI without Docker) skips it. To run it locally you
need Docker and the Testcontainers Go modules declared below.

## How to run

```bash
# 1. Add Testcontainers to go.mod (one-time):
cd services/identity
go get github.com/testcontainers/testcontainers-go@latest
go get github.com/testcontainers/testcontainers-go/modules/postgres@latest
go get github.com/testcontainers/testcontainers-go/modules/redis@latest
go get github.com/testcontainers/testcontainers-go/modules/redpanda@latest
go mod tidy

# 2. Run the full integration suite:
go test -tags=integration -v -timeout 10m ./test/integration/...

# 3. Run a single test:
go test -tags=integration -v -run TestRegister_HappyPath ./test/integration/...

# 4. Run unit tests (no Docker, no Testcontainers):
go test ./...
```

## Test layout

```
test/integration/
├── README.md                  this file
├── testkit/
│   ├── containers.go          spin-up Postgres + Redis + Redpanda
│   ├── server.go              wire the httpapi handler graph
│   ├── wait.go                polling helpers (no sleep)
│   └── http.go                request/response helpers
├── auth_register_test.go      POST /v1/auth/register — happy + duplicate
├── auth_login_test.go         POST /v1/auth/login — happy / bad / rate limit
├── auth_logout_test.go        POST /v1/auth/logout
├── csrf_test.go               X-CSRF-Token enforcement
├── idempotency_test.go        Idempotency-Key replay + conflict
├── health_test.go             /healthz, /readyz, /startupz
├── outbox_relay_test.go       outbox row -> Redpanda
├── jwt_internal_test.go       /internal/users/{id} — audience gating
└── password_reset_test.go     POST /v1/auth/password-reset/{request,confirm}
```

Every test file starts with `//go:build integration`. The build tag
means:

* CI without Docker: `go test ./...` runs unit tests only.
* CI with Docker: `go test -tags=integration ./...` runs both unit
  and integration tests.

## Isolation strategy

Each test gets a **dedicated Postgres database** created on the
shared Testcontainers Postgres (via `CREATE DATABASE`). Migrations run
on that database before the test starts; the database is dropped on
`t.Cleanup`. There is exactly **one** Redis container and **one**
Redpanda container for the whole suite; the integration helper gives
every test a fresh `idempotency:<test-name>` keyspace by flushing the
DB on setup.

Topic name for outbox tests is `identity.events.v1` (per
`contracts/events/identity.v1.yaml`). The relay writes to the same
topic the contract publishes to.

## What is NOT in this slice

These are deferred to slice 2+ and are explicitly skipped:

* Consumer-side contract tests (Pact with `wishlist`).
* Saga tests (the slice-1 outbox relay publishes only the
  `UserCreated` event; reservation saga lands in slice 3).
* Cross-service observability (Tempo / Prometheus scrapes).
* Performance / load tests.
