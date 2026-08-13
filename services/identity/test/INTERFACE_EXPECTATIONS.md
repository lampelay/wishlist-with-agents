# Interface Expectations for `services/identity/`

This document records the **minimum exported API** that the implementer
must provide in `services/identity/` so the unit + integration test suites
in this slice compile and run green. The test author (slice 1) and the
implementer are working in parallel; this file is the contract between
them.

If you change a function name, signature, or its error semantics,
**update this file** and the test suite together. The implementer and
the tester are expected to converge on these names within the slice;
any deviation is a deliberate breaking change that needs a one-liner
explanation in the PR.

## Path conventions

All paths are relative to `services/identity/`.

```
internal/domain/password/   password.go   -> password.Hasher, NewArgon2Hasher
internal/domain/idgen/      idgen.go      -> idgen.Generator, NewULID
internal/domain/user/       user.go       -> user.Email, user.PasswordComplexity
internal/domain/session/    session.go    -> session.New, Verify, Revoke
internal/domain/csrf/       csrf.go       -> csrf.Bind, csrf.Verify
internal/domain/emailhash/  emailhash.go  -> emailhash.Compute
internal/domain/outbox/     outbox.go     -> outbox.InsertInTx, outbox.Relay
```

## `internal/domain/password`

```go
package password

type Hasher interface {
    Hash(plaintext string) (string, error)
    Verify(encodedHash, plaintext string) (bool, error)
}

// NewArgon2idHasher returns a Hasher using Argon2id with library-default
// parameters. Tests pass fixed salt + parameters via NewArgon2idHasherParams.
func NewArgon2idHasher() Hasher

// NewArgon2idHasherParams returns a Hasher with explicit time/memory/threads
// so unit tests can pin a fast parameter set and keep CI under a second.
type Params struct {
    Time    uint32
    Memory  uint32
    Threads uint8
    KeyLen  uint32
    SaltLen uint32
}
func NewArgon2idHasherParams(p Params) Hasher

// ErrEmpty is returned when the plaintext is empty.
var ErrEmpty = errors.New("password: empty plaintext")
```

The encoded hash format is the PHC string format
(`$argon2id$v=19$m=...,t=...,p=...$<salt>$<hash>`) so it is portable
across library upgrades.

## `internal/domain/idgen`

```go
package idgen

type Generator interface {
    New() string
}

// NewULID returns a Generator that emits Crockford base32, time-ordered,
// 26-character ids. The implementation MUST satisfy testkit.IsValidULID.
func NewULID() Generator

// WithClock returns a Generator pinned to the given clock. Used by tests
// for deterministic id generation (so error messages are reproducible).
func WithClock(g Generator, c testkit.Clock) Generator
```

The implementer MAY use `oklog/ulid` or `github.com/ulid/spec`; the
constraint is the byte-level shape, not the library choice.

## `internal/domain/user`

```go
package user

type Email struct{ normalized string }

func ParseEmail(in string) (Email, error)
func (e Email) String() string                  // lowercased + trimmed
func (e Email) Equal(other Email) bool

// PasswordComplexity validates the minimum rules documented in
// contracts/openapi/identity.yaml#Password (min 12, ≥1 lower, ≥1 upper,
// ≥1 digit). Returns ErrTooShort / ErrNoLower / ErrNoUpper / ErrNoDigit.
type PasswordComplexity struct{}
func (PasswordComplexity) Validate(pw string) error
```

## `internal/domain/session`

```go
package session

type ID string

type Session struct {
    ID        ID
    UserID    string
    CreatedAt time.Time
    ExpiresAt time.Time
    RevokedAt *time.Time
    IP        string
    UserAgent string
}

// New opens a session with the given TTL (sliding on subsequent activity
// is a separate concern of the storage layer; this constructor only sets
// the initial ExpiresAt).
func New(userID string, ttl time.Duration, ip, ua string, clk testkit.Clock) (Session, error)

// Verify checks that the session is not revoked and not expired.
func (s Session) Verify(now time.Time) error

// Revoke marks the session as revoked at now. Idempotent: calling on an
// already-revoked session is a no-op.
func (s *Session) Revoke(now time.Time)

var ErrExpired = errors.New("session: expired")
var ErrRevoked = errors.New("session: revoked")
var ErrEmptyUserID = errors.New("session: empty user id")
```

## `internal/domain/csrf`

```go
package csrf

// Bind returns a per-session CSRF token. The token MUST be tied to the
// session id so a stolen cookie cannot be used with a forged header;
// the binding is opaque to the caller.
func Bind(sessionID string) string

// Verify compares token against the session-bound expected value in
// constant time. Returns ErrMismatch if token != expected.
func Verify(sessionID, token string) error

var ErrMismatch = errors.New("csrf: token mismatch")
```

## `internal/domain/emailhash`

```go
package emailhash

// Compute returns the salted SHA-256 hex digest of the normalized email.
// The output is exactly 64 lowercase hex chars and matches the
// `EmailHash` schema in contracts/events/identity.v1.yaml.
func Compute(salt, normalizedEmail string) string
```

## `internal/domain/outbox`

```go
package outbox

// Row is one pending event to publish.
type Row struct {
    ID          string  // messageId; idgen.New()
    AggregateID string  // partition key (userId for identity events)
    Type        string  // e.g. "identity.events.v1/UserCreated"
    Payload     []byte
    Headers     map[string]string
    CreatedAt   time.Time
    SentAt      *time.Time
}

// Relay publishes pending rows to Kafka with at-least-once semantics.
// `Once` runs a single iteration and returns the number of rows it
// published; tests call it instead of Run so the loop is bounded.
type Relay interface { Once(ctx context.Context) (int, error) }

// Publisher is the minimal broker adapter the relay talks to. Tests
// inject a fake Publisher that records calls and can simulate failures.
type Publisher interface {
    Publish(ctx context.Context, key []byte, headers map[string]string, payload []byte) error
}
```

## Test-time wiring

Integration tests assume the implementer exposes a `cmd/identity` binary
(or a `Run(ctx, cfg) error` entry point in `internal/server`) that can be
exercised through a real Postgres + Redis + Redpanda via Testcontainers.
The exact entry point is a wiring decision the implementer owns; the
integration test calls `NewServer(cfg).Handler()` to obtain an
`http.Handler` and feeds it to `httptest.NewServer`.
