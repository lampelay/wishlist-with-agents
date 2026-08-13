/**
 * Hand-mirrored types from `contracts/openapi/bff.yaml` and
 * `contracts/openapi/identity.yaml`.
 *
 * Slice 1 NOTE: per `contracts/README.md` §"Generation workflow" we
 * do **not** run client generation in slice 1. The codegen command
 * will be wired in slice 2:
 *
 *   npx --yes openapi-typescript contracts/openapi/bff.yaml \
 *     --output libs/clients/ts/bff.ts
 *
 * Until then types are hand-mirrored according to the contract and
 * must be kept in sync on every contract change. When that happens
 * this file gets replaced by the generated module.
 *
 * RULE: every field here comes from the contract. If you need a
 * field that is not in the contract, the contract is the thing to
 * change, not this file.
 */

// ---------------------------------------------------------------------------
// Primitives shared across both contracts
// ---------------------------------------------------------------------------

/** Opaque user id (ULID). Matches `^[0-9A-HJKMNP-TV-Z]{26}$`. */
export type UserId = string;

/** RFC 3339 UTC timestamp with explicit `Z` offset. */
export type UtcTimestamp = string;

/** Opaque token used for de-dup of writes. ULID. */
export type IdempotencyKey = string;

/** Decimal seconds, integer. */
export type DurationSeconds = number;

/**
 * RFC 9457 problem document (see `contracts/common/errors.yaml`).
 * The BFF sprays the same shape back to the browser; it never
 * re-shapes identity's problem into its own envelope.
 */
export interface Problem {
  type: string;
  title: string;
  status: number;
  detail?: string;
  instance?: string;
  traceId: string;
  errors?: FieldError[];
}

export interface FieldError {
  field?: string;
  code: string;
  message?: string;
}

// ---------------------------------------------------------------------------
// `contracts/openapi/bff.yaml` — the browser-facing surface
// ---------------------------------------------------------------------------

/** `RegisterForm` in bff.yaml. */
export interface RegisterForm {
  email: string;
  password: string;
  displayName: string;
}

/** `LoginForm` in bff.yaml. */
export interface LoginForm {
  email: string;
  password: string;
}

/** `UserPublicView` in bff.yaml. */
export interface UserPublicView {
  id: UserId;
  displayName: string;
  avatarUrl?: string;
}

/** `AuthView` in bff.yaml. */
export interface AuthView {
  user: UserPublicView;
  redirectTo?: string;
}

/**
 * `WishlistPageStub` in bff.yaml. The contract documents this as
 * the slice-1 response shape; it will be replaced by a real
 * `WishlistPage` in slice 2 (OPEN_QUESTIONS.md #4).
 *
 * `maxItems: 0` on the contract means the array is always empty
 * in slice 1. We type it as `unknown[]` because `never[]` would
 * reject even an empty literal assignment from external code.
 */
export interface WishlistPageStub {
  items: unknown[];
  nextCursor: string | null;
}

/** `BffHealth` in bff.yaml. */
export interface BffHealth {
  status: "ok" | "degraded" | "down";
  services: Array<{
    name: string;
    status: "ok" | "down";
    latencyMs?: number;
  }>;
}

// ---------------------------------------------------------------------------
// `contracts/openapi/identity.yaml` — what `AuthResult` looks like
// ---------------------------------------------------------------------------

/** `UserPublic` in identity.yaml. */
export interface UserPublic {
  id: UserId;
  displayName: string;
  locale?: string;
  createdAt: UtcTimestamp;
}

/** `AuthResult` in identity.yaml. */
export interface AuthResult {
  user: UserPublic;
  issuedJwt?: string;
}

/** `RegisterRequest` in identity.yaml. */
export interface RegisterRequest {
  email: string;
  password: string;
  displayName: string;
  locale?: string;
}

/** `LoginRequest` in identity.yaml. */
export interface LoginRequest {
  email: string;
  password: string;
}

/**
 * Loose body shape for the form-driven proxy routes. The contract
 * pins `additionalProperties: false` for each registered form, but
 * at runtime the BFF accepts the inbound form fields and lets
 * identity apply the final validation. This type is what the
 * route handlers decode to before forwarding.
 */
export interface AuthFormLike {
  email?: unknown;
  password?: unknown;
  displayName?: unknown;
  locale?: unknown;
  next?: unknown;
  idempotencyKey?: unknown;
}

/** `Health` in identity.yaml. */
export interface IdentityHealth {
  status: "ok" | "degraded" | "down";
  uptimeSeconds?: number;
  dependencies?: Array<{
    name: string;
    status: "ok" | "down";
    latencyMs?: number;
  }>;
}
