# 0008. Notification strategy

Date: 2026-08-13
Status: proposed

## Context

Уведомления о:
- приглашениях в общий вишлист;
- изменениях в общем вишлисте (добавлен/удалён item, поменялся owner,
  передан ownership);
- бронированиях (кто и что забронировал, передача, release).

Каналы: email (MVP), push (потом).

Правила:
- Изоляция burst-нагрузки (если SMTP ляжет — остальное работает).
- Не ломать user-path: цепочка не должна расти > 2 hops.
- Идемпотентность.
- DLQ + alerting.

## Decision

### Архитектура

- **Notification** — отдельный сервис. Владеет:
  - `templates` (Handlebars/Gotemplate),
  - `recipient_prefs` (что хочет получать, mute-окна),
  - `notification_log` (audit),
  - `outbox` (таблица событий outgoing delivery).
- **Команды, а не события:** остальные сервисы **знают**, что уведомление
  нужно; пишут команду `notification.commands.v1: SendInvitation` и т.п.
- Notification — единственный consumer этих команд.
- Это **команда, а не событие**, потому что SMTP endpoint, retry-budget,
  personalisation belongs to Notification. Skill явно запрещает называть
  события так, как будто это команды.

### Topic

`notification.commands.v1`. Партиционирование по `user_id` (recipient) —
гарантирует упорядоченность по пользователю.

### Шаги

```
Producer
  └─ outbox INSERT (notification_command row) ─► relay ─► broker
Notification consumer
  └─ inbox dedup
  └─ load template, recipient prefs, recipient address (Identity → API)
  └─ render
  └─ SMTP send (with timeout, retry, circuit breaker)
  └─ outbox INSERT (notification_delivered row) ─► audit
```

### Idempotency

- На стороне отправителя: producer command с `command_id` (ULID).
- Notification inbox: `(command_id, processed_at)` unique.
- Дубликат от retry-’а relay → idempotent skip.

### Таймауты / retries / breaker

- SMTP send: timeout 5s, retry 2x with jitter (policy-based),
  circuit breaker на SMTP-эндпоинт (open → локальный fallback).
- Fallback: лог audit + alert. Email можно «дослать» через replay из
  audit-таблицы.

### Шаблоны

- В БД (versioned), правятся code-first миграциями. Не в файловой системе
  контейнера — иначе rolling deploy теряет правки.
- Локализация: отдельные колонки `subject_ru`, `subject_en`, выбирается
  по `recipient.preferred_locale`.

### Recipient prefs

- `user_id`, `kind` (invitation, item_added, reserved, ownership_transferred),
  `channel` (email, push), `enabled`, `mute_until NULL`.
- API `GET /notification/prefs?user_id=...` (внутренний) для consumer.
- Read-your-own-writes: UI читает prefs через BFF → Notification.

### Что НЕ делает Notification

- Не владеет адресами пользователей. Identity — владелец. Notification
  делает sync GET `GET /internal/users/:id/contact` (timeout 1s, fallback —
  кэш на 1h).
- Не инициирует бизнес-процессы. Только доставка.

### Push (потом)

- Канал `push` добавляется позже. Структура каналов — enum в шаблонах,
  расширяется через новый версионированный шаблон.
- Push gateway (FCM/APNs) — адаптер в Notification. ADR на отдельной стадии.

### Failure modes

- Identity-user-contact lookup fails → retry once; если всё — фоллбэк:
  команда в DLQ с labels `MISSING_CONTACT`, retry once через 24h (через
  scheduled job).
- SMTP down → circuit breaker open → fast-fail; команды накапливаются
  в inbox, доставляются после half-open. Audit логирует failures.
- Template missing → DLQ, алерт. Без шаблона письмо не уходит.

### SLO

- p99 latency от получения команды до «provider accept» < 5s.
- Доставляемость (success / total) > 99.5% за 24h скользящий.
- DLQ depth alert > 0.

## Consequences

- Плюсы: SMTP/провайдер не валит основной домен; команды явные; prefs
  и templates версионируются; replay-процедура через audit.
- Минусы: дополнительный consumer-loop; sync GET к Identity при отправке
  (но это cold path, timer started из broker).
- User-path не страдает: уведомления — async, не блокируют UI.

## Alternatives considered

- **Notification в каждом сервисе (decentralized).** Отвергнут: шаблоны
  разъедутся, prefs хранить негде, retry/breaker логика дублируется.
- **Сторонний SaaS (SendGrid, Postmark).** Допустимо в будущем; MVP
  работает на собственном SMTP, чтобы не зависеть от аккаунта.
- **Событие вместо команды.** Отвергнут: имя `EmailSent` или `SendEmail`
  — это команда, не факт. И по skill публиковать «отправь письмо» как
  событие — anti-pattern.

## Related

- ADR 0001 — Notification сервис
- ADR 0003 — broker/outbox
- ADR 0004 — Identity owns user contacts
