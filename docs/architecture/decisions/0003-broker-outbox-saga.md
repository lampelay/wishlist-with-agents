# 0003. Broker, transactional outbox, and saga strategy

Date: 2026-08-13
Status: proposed

## Context

Кросс-сервисные взаимодействия в системе:

1. Wishlist меняется → Notification получает событие.
2. Reservation создаётся → Wishlist получает событие (статус item поменялся) →
   Notification получает событие.
3. Membership в общем вишлисте меняется → Sharing получает событие
   (инвалидация публичной ссылки), Notification получает событие.

Жёсткие правила (AGENTS.md):
- Никакой двойной записи в БД и брокер без transactional outbox.
- Никакого 2PC; только саги с компенсациями.
- Идемпотентные потребители.
- На каждый исходящий вызов — явный таймаут, ретраи с jitter, circuit breaker.

## Decision

### Broker

**Redpanda** (Kafka-API). Обоснование — ADR 0002. Топики:

| Topic | Producers | Consumers | Partition key | Retention |
| --- | --- | --- | --- | --- |
| `wishlist.events.v1` | wishlist | sharing, notification, reservation | `wishlistId` | 14d |
| `reservation.events.v1` | reservation | wishlist, notification | `itemId` | 14d |
| `membership.events.v1` | wishlist | sharing, notification | `wishlistId` | 14d |
| `identity.events.v1` | identity | wishlist, notification, sharing | `userId` | 30d |
| `notification.commands.v1` | anything | notification | `userId` | 1d |
| `notification.dlq.v1` | notification | (operator) | — | 14d |
| `<service>.outbox-relay.dlq.v1` | relay | (operator) | — | 14d |

Партиционирование по aggregate id — гарантирует упорядоченность событий
для одной сущности. Кросс-партиционный порядок не гарантирован.

### Transactional outbox (mandatory pattern)

Каждый сервис, публикующий события, использует один и тот же паттерн:

1. В **одной локальной транзакции** с бизнес-изменением пишется строка в
   таблицу `outbox` (схема: `id`, `aggregate_id`, `type`, `payload`, `headers`,
   `created_at`, `sent_at NULL`).
2. **Relay** (отдельный процесс в deployment unit, либо sidecar) периодически
   выбирает `sent_at IS NULL` батчами (`SELECT ... FOR UPDATE SKIP LOCKED`),
   публикует в брокер, помечает `sent_at` после подтверждения от брокера.
3. Relay **at-least-once** — дубликаты ловит потребитель через `inbox`.

Никакого прямого `producer.send` в коде бизнес-операции. Это code-smell, ловится
ревью.

### Idempotent consumers (mandatory)

Каждый consumer в том же DB-transaction, что и эффект, пишет в таблицу
`inbox` запись `(message_id, processed_at, result_hash)`. Дубликаты пропускаются.
Помимо dedup, доменная операция сама должна быть идемпотентной (set-state,
unique constraint на natural key). `seen`-set в памяти не считается.

### Saga: бронирование

Сага **оркестрируется** Reservation-сервисом (явный state machine — лучше
отлаживается, чем хореография). Шаги:

```
1. RESERVE_STARTED       (persist reservation in PENDING)
2. CHECK_WISHLIST_ITEM   (consume wishlist.item snapshot from local read model)
                          fails → REJECTED (terminal)
3. APPLY_RESERVATION     (emit reservation.events.v1: ReservationCreated)
                          failure → RELEASE_PENDING
4. UPDATE_READ_MODEL     (consume by wishlist, update item.reservation_status)
                          failure → compensation: emit ReservationCancelled
5. NOTIFY                (emit notification.commands.v1)
                          failure → at-least-once retry; eventual best-effort
```

Компенсации: явные (release hold, undo notification), **не** rollback DB.
Saga state persists в БД Reservation, переживает рестарт. Coordinator
восстанавливается по таблице.

### Timeouts, retries, circuit breakers

- На каждом outgoing call (HTTP outbound, gRPC outbound, broker publish,
  DB query) — явный timeout, пропагируемый deadline downstreams.
- Ретраи: exponential backoff + jitter, 2–3 attempts, **только** на idempotent
  операции и только на transient failures.
- Circuit breaker per dependency: open → fail fast → half-open → probes.
- Ретраи только на **одном** слое. Не делать nested retries.

### DLQ

- На каждый consumer — DLQ-trail. После превышения retry budget → parking lot.
- DLQ alerting: depth > 0 → page. Replay procedure задокументирована runbook.
- Без DLQ-инфраструктуры бизнес-события не считаются production-ready.

## Consequences

- Плюсы: гарантированная at-least-once доставка + idempotent consumer =
  observed exactly-once. Саги дают явный workflow.
- Минусы: relay — дополнительный компонент, его надо мониторить. Saga добавляет
  сложность в коде Reservation.
- Операционная нагрузка: один Redpanda + relay-per-service. В docker-compose —
  Redpanda single-node, в прод — 3-node.

## Alternatives considered

- **Choreography (no central coordinator).** Отвергнута для бронирования —
  3+ шагов, money adjacent, лучше держать явный state machine.
- **RabbitMQ.** Нет replay-семантики; CQRS read models сложнее.
- **NATS JetStream.** Хороший вариант, но в команде меньше экспертизы и
  tooling беднее. Не отвергнут окончательно — пересмотр при выходе за
  текущие лимиты.
- **CDC (Debezium) вместо polling outbox.** Допустимая альтернатива,
  отложена: требует logical replication slot, сложнее в docker-compose.
  Пересмотр в ADR позже.

## Related

- ADR 0001 — decomposition
- ADR 0006 — reservation strategy (потребитель этой инфраструктуры)
- ADR 0008 — notification strategy
