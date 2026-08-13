# 0002. Technology stack

Date: 2026-08-13
Status: proposed

## Context

Проект — веб-приложение, k8s в проде, docker-compose локально. Приоритет
«быстрое горизонтальное масштабирование нагрузки». Команда MVP маленькая, поэтому
нужно минимизировать количество рантаймов и внешних систем.

Правила (`microservice-architecture` skill):
- не мешать больше двух рантаймов без записанной причины;
- выбирать стек один раз, зафиксировать ADR-ом;
- учитывать team fluency, ecosystem, operational footprint, typed contract tooling.

## Decision

| Слой | Выбор | Почему |
| --- | --- | --- |
| Backend runtime | **Go 1.22+** (chi или gin, sqlc/pgx, otel sdk) | Низкий memory per instance, быстрый cold start, дешёвое горизонтальное масштабирование, отличные драйверы PG/Redis/Kafka/OTel. |
| Frontend + BFF | **Next.js (App Router), TypeScript** | SSR + Server Actions как BFF, cookie-session, тот же TS-стек что и UI, server components для агрегации. |
| Per-service DB | **PostgreSQL 16** | Реляционные инварианты (wishlist/membership), JSONB для гибких полей, FTS вместо отдельного движка поиска. |
| Брокер | **Redpanda** (Kafka-API совместимый) | Kafka-семантика (партиции, ordering, replay), но без ZooKeeper, быстрый старт в docker-compose. |
| Cache / rate-limit | **Redis 7** | Сессии (если выйдем из cookie-only), rate-limit, кэш публичных read-through, idempotency keys. |
| Internal transport | **gRPC** (protobuf) | Type-safe, стримы, дешёвые клиенты, deadline propagation. |
| External transport | **REST/OpenAPI** на BFF | Для браузера, дебагабельность, контракт-первый. |
| Observability | **OpenTelemetry (OTLP)** → Tempo (traces) + Prometheus (metrics) + Loki (logs) | Open-source, vendor-neutral, единый SDK. |
| Contract tooling | **buf** (proto), **oasdiff** (OpenAPI) | CI-проверка breaking changes. |
| Schema migrations | **goose** (per service) | Forward-only, expand/contract в коде. |
| Container | **distroless/static** базовый образ | Минимум CVE, дешёвый деплой. |
| Orchestration | **k8s** (prod), **docker-compose** (dev) | По требованию. |

### Принципы

- **Один runtime для backend** (Go). Альтернатива TypeScript (Node) рассмотрена —
  проигрывает по $/req и memory ceiling на тяжёлом read-пути wishlist.
- **Один движок БД** (PostgreSQL). Избегаем «6 движков ради 4 сервисов».
- **Один брокер** (Redpanda), один кэш (Redis). Если позже нужен второй брокер —
  отдельный ADR.
- **Frontend стек общий** (Next.js + TS) — это разрешённое исключение, т.к.
  frontend всегда один.
- **Shared libs** (`libs/`): только telemetry bootstrap, generated contract clients,
  чистые утилиты. Никакой domain-логики.

## Consequences

- Плюсы: предсказуемая стоимость инстанса, единая on-call модель, единый OTel SDK,
  общий CI pipeline-шаблон.
- Минусы: Go требует больше boilerplate (repository, sqlc). Это offset’ится
  производительностью и стабильностью.
- Любой будущий «давайте возьмём Python для ML» — отдельный ADR с обоснованием.
- При масштабировании до десятков сервисов Go — операционно ок. Если станет
  сотня — пересмотреть.

## Alternatives considered

- **TypeScript (NestJS) end-to-end.** Проигрывает по $/req на горячих read-путях;
  event-loop contention под бронированиями.
- **Java/Kotlin (Spring Boot).** Зрелая экосистема, но cold start и memory
  проигрывают Go; нет MVP-выигрыша.
- **Python (FastAPI).** Только если появится ML-нагрузка внутри (не предвидится).
- **MySQL** вместо PostgreSQL. Проигрывает по JSONB, FTS, advanced indexing.
- **NATS / RabbitMQ** вместо Redpanda. NATS хорош, но нет replay-семантики,
  нужной для read-model. RabbitMQ — нет log-стиля, CQRS сложнее.
- **Apache Kafka** vanilla. Тот же API, но тяжелее в эксплуатации (ZooKeeper/KRaft
  уже убран, но Redpanda сразу проще и совместим с Kafka-клиентами).
- **OpenSearch / Elasticsearch** для поиска. Postgres GIN + tsvector покрывает
  сценарий «поиск по своим вишлистам» до десятков тысяч items/user. Отдельный
  движок — ADR при превышении.

## Related

- ADR 0001 — decomposition
- ADR 0003 — broker + outbox + saga
- ADR 0007 — search strategy (использует Postgres FTS)
