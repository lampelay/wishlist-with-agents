# ----------------------------------------------------------------------------
# Wishlist — root Makefile.
#
# Convenience targets for local development. The hard logic lives in
# `deploy/compose/` and `deploy/docker/`; this file is a thin facade so
# developers don't have to remember paths or flags.
#
# Convention:
#   make compose-up        — full stack (excludes --profile migrate)
#   make compose-down      — stop containers, keep volumes
#   make compose-reset     — stop AND wipe volumes (DESTRUCTIVE)
#   make compose-logs      — follow logs
#   make lint-contracts    — redocly lint (requires @redocly/cli)
#   make test-services     — convenience alias for the CI test workflow
# ----------------------------------------------------------------------------

COMPOSE_DIR  := deploy/compose
COMPOSE_FILE := $(COMPOSE_DIR)/docker-compose.yml
ENV_FILE     := $(COMPOSE_DIR)/.env

# Use the docker compose v2 plugin explicitly.
COMPOSE := docker compose --env-file $(ENV_FILE) -f $(COMPOSE_FILE)
COMPOSE_MIGRATE := $(COMPOSE) --profile migrate

# If $(ENV_FILE) is absent, fall back to the example so `make compose-up`
# works on a fresh checkout without a manual `cp .env.example .env`.
ifeq ($(wildcard $(ENV_FILE)),)
	COMPOSE := docker compose --env-file $(COMPOSE_DIR)/.env.example -f $(COMPOSE_FILE)
		COMPOSE_MIGRATE := $(COMPOSE) --profile migrate
endif

.PHONY: help compose-up compose-down compose-reset compose-logs \
        compose-ps compose-infra migrate lint-contracts test-services

help: ## Show available targets.
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  %-22s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

compose-up: ## Bring up the full stack (infra + services whose source is present).
	$(COMPOSE) up -d

compose-infra: ## Bring up postgres + redis + redpanda only.
	$(COMPOSE) up -d postgres redis redpanda

compose-down: ## Stop the stack. Keeps volumes.
	$(COMPOSE) down

compose-reset: ## Stop the stack AND wipe all volumes. DESTRUCTIVE.
	$(COMPOSE) down -v

compose-logs: ## Follow logs of the running stack.
	$(COMPOSE) logs -f

compose-ps: ## Show running services and their health.
	$(COMPOSE) ps

migrate: ## Run the identity database migrations (one-shot, profile-gated).
	$(COMPOSE_MIGRATE) run --rm identity-migrate

# Lint OpenAPI / AsyncAPI contracts. Requires @redocly/cli and
# @asyncapi/cli on the host (or run via `npx`).
lint-contracts: ## Lint OpenAPI and AsyncAPI contracts with redocly/asyncapi.
	@command -v redocly >/dev/null 2>&1 || { \
		echo "redocly not found; install with: npm i -g @redocly/cli" >&2; \
		exit 1; \
	}
	redocly lint contracts/openapi/*.yaml
	@command -v asyncapi >/dev/null 2>&1 || { \
		echo "asyncapi not found; install with: npm i -g @asyncapi/cli" >&2; \
		exit 1; \
	}
	asyncapi lint contracts/events/*.yaml

# Shortcut for the per-service test matrix. Implemented in slice 2 once
# the implementer ships source. For now this is a guardrail: it does not
# silently do the wrong thing if services/<name>/ is empty.
test-services: ## Run per-service unit tests (no-op when source tree is absent).
	@if [ -d services/identity ]; then \
		echo "→ services/identity found, run go test there"; \
		cd services/identity && go test ./...; \
	else \
		echo "services/identity not present yet (slice-1); skipping"; \
	fi
	@if [ -d services/bff ]; then \
		echo "→ services/bff found, run pnpm test there"; \
		cd services/bff && pnpm test; \
	else \
		echo "services/bff not present yet (slice-1); skipping"; \
	fi
