# 0006. Reservation strategy: idempotency, concurrency, notifications

Date: 2026-08-13
Status: proposed

## Context

Бронирование подарков — критический сценарий:
- Несколько участников общего вишлиста могут одновременно бросить «застолбить».
- Бронь можно снять и передать другому.
- Уведомления о бронировании идут владельцам (чтобы не купить дубль).
- Должна быть видна в реальном времени другим участникам.

Жёсткие правила:
- Без 2PC; только саги.
- Идемпотентные потребители.
- Таблица резерваций — `reservations` — единственный writer Reservation-сервиса.
- Sync chain ≤ 2 hops.

## Decision

### Модель данных (Reservation)

```
reservation
  id              ULID
  item_id         ULID          -- wishlist_item.id
  wishlist_id     ULID          -- денормализованное для партиционирования
  user_id         ULID          -- кто забронировал
  status          ENUM('active','released','transferred')
  created_at, updated_at, released_at NULL
  -- unique constraint: (item_id) WHERE status='active'
  -- именно partial unique index — защита от гонки "duplicate active"
```

`partial unique` на `item_id` активной брони — это **главный concurrency-инвариант**.
Гарантирует: невозможно иметь две активных брони на один item.

### Saga (оркестратор — Reservation)

```
1. ReserveRequested (item_id, user_id, idempotency_key)
   │
   ├─▶ 2. ValidateMembership
   │     reads local read-model membership (projected from wishlist.events.v1)
   │     user must be owner|member of wishlist (item.wishlist_id)
   │     failure → saga REJECTED_NO_MEMBERSHIP
   │
   ├─▶ 3. AcquireActiveReservation
   │     INSERT INTO reservation (... status='active') 
   │     -- partial unique index: на конфликте → 23505 SQLSTATE
   │     -- конфликт означает "уже кем-то забронирован" → REJECTED_TAKEN
   │
   ├─▶ 4. EmitEvent reservation.events.v1: ReservationCreated
   │     via outbox (atomic with INSERT)
   │
   ├─▶ 5. Wishlist consumes → updates item.reservation_status + reserved_by_user_id
   │     (read-model обновляется; возможен лаг)
   │
   └─▶ 6. Notification consumes → email владельцам wishlist
         (best-effort; DLQ alerting)
```

### Конкурентность

- **Два пользователя бронируют одновременно.** Один INSERT проходит, второй
  ловит 23505 на partial unique. Не надо optimistic locking, не надо
  сравнения-then-update. Postgres сам сериализует.
- **Один пользователь шлёт два запроса.** Идемпотентность через
  `Idempotency-Key` header (TTL 24h, hash → response). Повторный POST с тем
  же ключом возвращает кэшированный ответ, не пытается INSERT.
- **Crash между INSERT и outbox-emit.** Не бывает — outbox пишется
  в той же транзакции.
- **Consumer duplicate (relay at-least-once).** Wishlist consumer
  идempotentен: `UPDATE item SET reservation_status=... WHERE id=? AND
  reservation_status != 'reserved_by_actual_user'`. Простая set-state.

### Release / Transfer

- **Release**: `UPDATE reservation SET status='released', released_at=now()`
  WHERE id=? AND user_id=? AND status='active'. Owner or member who placed it.
  Emit `ReservationReleased`.
- **Transfer**: атомарно в одной транзакции Reservation-сервиса:
  1. старая активная → статус `transferred`;
  2. новая активная insert (другой user_id, тот же item_id).
  Partial unique допускает это, потому что старая уже не 'active'.
  Emit `ReservationTransferred` с {from, to, item_id}.

### Read model в Wishlist

Wishlist подписан на `reservation.events.v1` и обновляет
`wishlist_item.reservation_status` + `reserved_by_user_id`. Это **CQRS**
для быстрого отображения «кто застолбил». Конкурентные сценарии
разруливаются через Reservation-инвариант, не через Wishlist-обновление.

### Membership-revoke во время активной брони

- Если user удалён из wishlist, его `active` reservation остаётся
  (принципиально — Reservation независим от Wishlist membership
  по данным).
- Альтернатива: авто-release при leave. **Отвергнута** — пользователь явно
  покинул вишлист, но купить подарок может (orphan-резерв обретает смысл).
- UX: показываем в Wishlist `reserved_by` с пометкой «больше не участник».
- Edge: при `WishlistMemberRemoved` Reservation получает событие; если owner
  policy = «release чужих броней» — флаг в Admin. MVP: НЕ релизим.

### Saga failure modes

- `REJECTED_NO_MEMBERSHIP` — пользователь не в вишлисте. UI 403.
- `REJECTED_TAKEN` — кем-то уже забронирован. UI 409 + текущий holder.
- `SAGA_TIMEOUT` — вышло время ожидания read-model membership
  (membership-event lag). UI 503 + retry с idempotency key.
- Compensation: на 4–5 сбоях saga переходит в `FAILED` → оператор
  (runbook) смотрит DLQ. Compensation: `UPDATE reservation SET
  status='released'` (semantic release, owned by saga).

### Уведомления

`Notification` подписан на `reservation.events.v1` и шлёт email
владельцам wishlist: «Petr забронировал ‘Сковорода’ в вашем общем
вишлисте ‘День рождения Ани’». Идемпотентность: по `reservation.id`
Notification поддерживает `inbox` дедуп.

## Consequences

- Плюсы: partial unique index = формальное доказательство инварианта.
  Сага explicit → дебагабельна. Стоимость write = 1 INSERT + 1 outbox row.
- Минусы: eventual consistency — Wishlist item.reservation_status виден
  с лагом (миллисекунды). UX компенсирует оптимистичный UI: «Бронирую…» →
  «Застолблено» / «Уже занято».
- Membership read-model — отдельный контур, требует care: проекция
  пишется в `wishlist_member_projection` (Reservation-локальная),
  rebuildable.

## Alternatives considered

- **Atomic reservation в Wishlist (single-service).** Отвергнут: нарушает
  ADR 0001, бьёт по независимому deploy/scale.
- **Optimistic locking по version.** Хуже для конкурентной нагрузки:
  требует транзакционной проверки версии, ниже throughput.
- **Distributed lock (Redis).** Лишний движок для одной доменной таблицы.
- **Pessimistic lock.** Postgres-сериализация INSERT уже даёт это бесплатно.
- **Choreography (no central coordinator).** Хуже для 3+ шагов.

## Related

- ADR 0001 — Reservation сервис
- ADR 0003 — broker/outbox/saga
- ADR 0005 — membership model
- ADR 0008 — notification
