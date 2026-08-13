# 0001. Service decomposition and data ownership

Date: 2026-08-13
Status: proposed

## Context

Wishlist-приложение с веб-интерфейсом. Функциональный охват:

1. Свои и общие вишлисты (несколько владельцев/участников, изменяемый состав).
2. Шаринг по публичным ссылкам и приглашениям.
3. Бронирование подарков с возможностью снять/передать.
4. Уведомления (email MVP, push в перспективе).
5. Интеграция с внешними каталогами товаров через абстракцию «провайдер».

Целевая среда — k8s, приоритет «быстрое горизонтальное масштабирование нагрузки».

Согласно правилам проекта (`microservice-architecture` skill), microservices оправданы
только при наличии одного из: разная частота деплоя, разный профиль масштабирования,
разное владение, жёсткая изоляция, разный runtime. Перед сплитом нужно явно зафиксировать,
какие из этих причин действуют.

## Decision

Система разбивается на 7 единиц деплоя. Сплит обоснован не эстетикой, а разными
профилями нагрузки и жёсткими границами изоляции.

### Карта сервисов и владение данными

| Сервис | Назначение (одной фразой) | Owns (data) | Does NOT own (reads via API/events) |
| --- | --- | --- | --- |
| `identity` | Учётные записи, креды, сессии. | `users`, `credentials`, `sessions` | Profile (там же), публичные имена |
| `wishlist` | Вишлисты (свои и общие), товары, membership. | `wishlists`, `items`, `membership`, `membership_audit` | Login пользователя (Identity), состояние брони (Reservation, через events) |
| `reservation` | Бронирования подарков: create/release/transfer, saga-координатор. | `reservations`, `reservation_saga` | Состав вишлиста (Wishlist, через events), профиль бронирующего (Identity) |
| `sharing` | Публичные ссылки, приглашения, гостевой read. | `share_links`, `invitations`, `public_read_cache` | Содержимое вишлиста (Wishlist API), users (Identity) |
| `catalog` | Абстракция каталог-провайдера, дефолтный провайдер. | `catalog_items_cache`, `provider_config` | Catalog external API (outside) |
| `notification` | Доставка уведомлений (email MVP, push потом). | `notification_templates`, `notification_log`, `recipient_prefs` | Триггеры (events), контент (events) |
| `bff` | Web BFF: cookie-session, агрегация, рендер. | Ничего собственного (state-less); либо локальный кэш агрегаций | Всё читает через API |

### Почему именно эти границы

- **`identity` отдельно.** Безопасность, hard isolation, готовый к выносу наружу
  (OIDC) без переделки. Своя БД и свои credentials обязательны.
- **`wishlist` отдельно.** Ядро домена. Владелец всех инвариантов вишлиста
  (множество items, membership, каскадное удаление). На горячем пути — read-heavy
  с write-всплесками по добавлению.
- **`reservation` отдельно.** Высококонкурентный write на конкретный item,
  saga-координатор, отдельный контур consistency. В Wishlist-таблице это
  раздуло бы schema и смешало бы инварианты.
- **`sharing` отдельно.** Принципиально другой traffic profile: unauthenticated
  read-heavy (публичные ссылки), потенциально кэшируемый на edge. Membership
  меняется быстро, но это не основной read-path. Сплит позволяет изолировать
  публичный трафик и применить отдельные rate limits.
- **`catalog` отдельно.** Внешние IO, нестабильность поставщиков, изоляция
  rate-limit / circuit breaker. Кэш — собственная сущность.
- **`notification` отдельно.** Burst write (рассылка), изоляция шаблонов,
  изоляция «если SMTP ляжет — остальное работает». Отдельный SLA.
- **`bff` отдельно.** Cookie-session, агрегация, гарантия ≤ 2 sync hops,
  рендеринг. Не пускать браузер напрямую к доменным сервисам.

### Ограничения, защищаемые этой декомпозицией

- Своя БД per service. Никаких shared-database, даже read-only.
- Один ownership per dataset: `wishlists` — только Wishlist, `reservations` — только
  Reservation, `users` — только Identity.
- Синхронная цепочка на user-path ≤ 2 hops. Достигается: BFF агрегирует,
  Reservation пишет в свою БД и публикует событие (не вызывает Wishlist синхронно).
- Идемпотентные потребители — обязательное требование, проверяется в каждом
  сервисе, потребляющем события.

## Consequences

- Плюсы: независимый deploy cadence (wishlist evolves faster than catalog),
  независимый scale (sharing cache > reservation write), изоляция blast radius
  (SMTP outage не валит wishlist API), соответствие правилам «boundary smell test».
- Минусы: 7 CI pipelines, 7 релизов, 7 SLO, операционная сложность. Для MVP
  это оверкилл по команде, но не по нагрузке — поэтому мы здесь.
- Появляется необходимость в saga-координации (бронирование) — отдельный ADR
  (0003).
- Membership хранится в Wishlist; Sharing читает/дополняет через API событиями —
  eventual consistency для публичных ссылок на момент редактирования.

## Alternatives considered

- **Modular monolith.** Отвергнут: уведомления и каталог имеют принципиально
  иной профиль нагрузки и риск изоляции; бронирования требуют saga, которую
  лучше держать в отдельном контексте. Принцип «быстрое масштабирование»
  упирается в монолит как единицу масштабирования.
- **4 сервиса (склейка Wishlist+Reservation+Sharing, Identity, Notification,
  BFF).** Отвергнут: Reservation выделен из-за конкурентных writes и saga;
  Sharing выделен из-за публичного traffic profile.
- **Entity-per-service (`user-service`, `email-service`, `link-service`).**
  Отвергнут как anti-pattern (skill: «chatty coupling, distributed joins»).
- **Микрофронтенды.** Не требуются — единственное web-приложение.

## Related

- ADR 0002 — стек
- ADR 0003 — broker, outbox, saga
- ADR 0004 — auth strategy
- ADR 0005 — shared wishlist model
- ADR 0006 — reservation strategy
- ADR 0007 — search strategy
- ADR 0008 — notification strategy
