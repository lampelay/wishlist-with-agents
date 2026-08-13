/**
 * Typed HTTP client to the `identity` service.
 *
 * Why this file exists: the BFF is the browser's only trust boundary
 * (ADR 0004). Every cross-service call goes through this wrapper so
 * that:
 *
 *   1. The browser's `__Host-session` cookie is forwarded to identity
 *      unchanged. We never set, parse, or rewrite the session value.
 *   2. The `__Host-csrf` companion cookie is read by the BFF (it is
 *      non-HttpOnly by contract) and forwarded as `X-CSRF-Token` on
 *      non-GET requests. This is the "double-submit cookie" CSRF
 *      posture documented in identity.yaml.
 *   3. The `X-Forwarded-Service: bff` header is set on every request
 *      because identity's ingress requires it.
 *   4. Tracing: if a `traceparent` header is present in the incoming
 *      request, we propagate it; otherwise we mint a new one. The
 *      trace id is returned to the caller so it can be logged with
 *      every error.
 *   5. Idempotency-Key: callers can supply one; if they don't, we
 *      mint a ULID per request so a retry-on-network-failure is
 *      safe. (See contracts/common/idempotency.yaml.)
 *   6. Timeouts: every call carries a per-call timeout. The BFF does
 *      not retry; that is the gateway's job (one retry layer only).
 *   7. Errors: identity's `application/problem+json` is parsed and
 *      rethrown as a `BffError` so the route handler can decide
 *      whether to forward it as-is or wrap it.
 *
 * RULE: do NOT add `fetch(...)` anywhere in components or route
 * handlers. Always go through here. Per the AGENTS.md forbid-list,
 * retry belongs to one layer.
 */

import { ulid } from "ulid";
import { env } from "./env";
import { BffError } from "./errors";
import type { Problem } from "../contract/types";

/**
 * Identity client options.
 *
 * `forwardSession` — when true (the default), the browser's session
 * cookie is forwarded to identity. Pass `false` for anon endpoints
 * that explicitly take no authentication (e.g. `/healthz`).
 */
export interface IdentityRequestOptions {
  method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  path: string;
  /**
   * Browser request headers. The BFF reads the session/CSRF cookies
   * from here and never copies them into a long-lived store.
   */
  incomingHeaders: Headers;
  /**
   * Body payload. If it is a plain object it is JSON-encoded; strings
   * are passed through as-is (useful for form-encoded bodies).
   */
  body?: unknown;
  /**
   * Override the idempotency key. The caller can pass a deterministic
   * value (e.g. derived from a form-rendered ULID) to deduplicate
   * retries issued by the user's own browser.
   */
  idempotencyKey?: string;
  /**
   * Per-call timeout in milliseconds. Default 5s for safe-by-default.
   */
  timeoutMs?: number;
  /**
   * Whether to forward the browser session cookie. Default true.
   */
  forwardSession?: boolean;
  /**
   * Optional pre-built `URLSearchParams` for form-encoded bodies.
   */
  formBody?: URLSearchParams;
}

export interface IdentityResponse<T> {
  status: number;
  body: T;
  /** Headers from identity (including any `Set-Cookie` to echo). */
  headers: Headers;
  /** Trace id of the request, propagated or minted. */
  traceId: string;
}

/**
 * Standard fetch wrapper. Throws `BffError` on any non-2xx response.
 */
export async function callIdentity<T>(
  opts: IdentityRequestOptions,
): Promise<IdentityResponse<T>> {
  const url = new URL(opts.path, env.IDENTITY_URL);
  const headers = new Headers();

  // 1. Trace context propagation. If the inbound request carries a
  //    W3C traceparent, we keep it; otherwise we mint one. We never
  //    strip upstream context — the gateway is the only place that
  //    decides trust on incoming traces.
  const traceId = mintOrPropagateTraceId(opts.incomingHeaders, headers);

  // 2. X-Forwarded-Service — required by identity's ingress on
  //    every /v1/auth/* path. We add it on every request for cost
  //    of fewer surprises if a path's ingress rule changes.
  headers.set("X-Forwarded-Service", "bff");

  // 3. Idempotency-Key. On non-GET we always send one. The header is
  //    optional per the contract; we mint it server-side so a
  //    network-level retry cannot double-write.
  const method = opts.method.toUpperCase();
  if (method !== "GET") {
    headers.set("Idempotency-Key", opts.idempotencyKey ?? ulid());
  }

  // 4. Content-Type + body.
  if (opts.formBody) {
    headers.set("Content-Type", "application/x-www-form-urlencoded");
  } else if (opts.body !== undefined && method !== "GET") {
    headers.set("Content-Type", "application/json");
  }

  // 5. Cookie + CSRF forwarding. The session cookie is HttpOnly and
  //    therefore not visible to JS; we forward it via the
  //    `cookie` header on the outbound request. The CSRF cookie is
  //    non-HttpOnly by contract (because the browser must echo it
  //    back as `X-CSRF-Token` on non-GET), so we forward it both
  //    as part of the cookie jar and as the dedicated header.
  const forwardSession = opts.forwardSession !== false;
  if (forwardSession) {
    forwardCookies(opts.incomingHeaders, headers);
  }
  if (method !== "GET" && method !== "HEAD") {
    forwardCsrfHeader(opts.incomingHeaders, headers);
  }

  // 6. Build the request body.
  let body: BodyInit | undefined;
  if (opts.formBody) {
    body = opts.formBody.toString();
  } else if (opts.body !== undefined && method !== "GET") {
    body = JSON.stringify(opts.body);
  }

  // 7. Timeout via AbortSignal. Default 5s per call.
  const timeoutMs = opts.timeoutMs ?? 5_000;
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeoutMs);
  // Make sure we always clear the timer — even on throw.
  let response: Response;
  try {
    response = await fetch(url, {
      method,
      headers,
      body,
      signal: ctrl.signal,
      // Disable Next's fetch dedupe — we manage caching explicitly.
      cache: "no-store",
    });
  } catch (err) {
    clearTimeout(timer);
    if (err instanceof DOMException && err.name === "AbortError") {
      throw new BffError({
        status: 504,
        code: "upstream_timeout",
        detail: `identity timed out after ${timeoutMs}ms`,
        traceId,
        cause: err,
      });
    }
    throw new BffError({
      status: 502,
      code: "upstream_unreachable",
      detail: "failed to reach identity",
      traceId,
      cause: err,
    });
  }
  clearTimeout(timer);

  // 8. Parse response. Identity speaks application/json on success
  //    and application/problem+json on failure (RFC 9457).
  const contentType = response.headers.get("Content-Type") ?? "";
  const isJson = contentType.includes("application/json");
  const isProblem = contentType.includes("application/problem+json");
  let parsed: unknown;
  if (isJson || isProblem) {
    try {
      parsed = await response.json();
    } catch {
      parsed = null;
    }
  } else {
    parsed = null;
  }

  if (!response.ok) {
    const problem: Problem | null = isProblem
      ? (parsed as Problem)
      : (parsed as Problem | null);
    throw new BffError({
      status: response.status,
      code: problem?.type ?? `${response.status}`,
      title: problem?.title,
      detail: problem?.detail,
      errors: problem?.errors,
      traceId: problem?.traceId ?? traceId,
      upstreamHeaders: response.headers,
    });
  }

  return {
    status: response.status,
    body: parsed as T,
    headers: response.headers,
    traceId,
  };
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

/**
 * Forward the inbound `Cookie` header to identity, but only the
 * session/CSRF names this BFF knows about. Names come from env so the
 * local-dev fallback (`sec-session` etc.) is supported.
 */
function forwardCookies(
  incoming: Headers,
  outbound: Headers,
): void {
  const raw = incoming.get("cookie");
  if (!raw) return;
  const wanted = new Set([
    env.SESSION_COOKIE_NAME,
    env.CSRF_COOKIE_NAME,
  ]);
  const kept: string[] = [];
  for (const pair of raw.split(";")) {
    const trimmed = pair.trim();
    if (!trimmed) continue;
    const eq = trimmed.indexOf("=");
    if (eq < 0) continue;
    const name = trimmed.slice(0, eq).trim();
    if (wanted.has(name)) {
      kept.push(trimmed);
    }
  }
  if (kept.length > 0) {
    outbound.set("Cookie", kept.join("; "));
  }
}

/**
 * Read `__Host-csrf` from the inbound cookie jar and set it as
 * `X-CSRF-Token` on the outbound request. This is the
 * double-submit-cookie posture (the cookie is non-HttpOnly so the
 * browser can read it; the server compares the header value to the
 * session-bound value in constant time).
 */
function forwardCsrfHeader(
  incoming: Headers,
  outbound: Headers,
): void {
  const raw = incoming.get("cookie");
  if (!raw) return;
  for (const pair of raw.split(";")) {
    const trimmed = pair.trim();
    const eq = trimmed.indexOf("=");
    if (eq < 0) continue;
    const name = trimmed.slice(0, eq).trim();
    if (name === env.CSRF_COOKIE_NAME) {
      const value = trimmed.slice(eq + 1).trim();
      if (value.length > 0) {
        outbound.set("X-CSRF-Token", value);
      }
      return;
    }
  }
}

/**
 * Trace propagation. We accept W3C traceparent (the standard) and
 * traceId standalone; otherwise we mint a 32-hex-char id. The
 * returned traceId is the 32-char piece we use in logs and Problem
 * responses.
 */
function mintOrPropagateTraceId(
  incoming: Headers,
  outbound: Headers,
): string {
  const tp = incoming.get("traceparent");
  if (tp) {
    // Format: 00-<trace-id 32 hex>-<span-id 16 hex>-<flags 2 hex>
    const parts = tp.split("-");
    if (parts.length >= 2 && /^[0-9a-f]{32}$/i.test(parts[1] ?? "")) {
      const traceId = (parts[1] ?? "").toLowerCase();
      outbound.set("traceparent", tp);
      return traceId;
    }
  }
  const t = incoming.get("x-trace-id");
  if (t && /^[0-9a-f]{8,64}$/i.test(t)) {
    outbound.set("x-trace-id", t);
    return t.toLowerCase();
  }
  const fresh = mintTraceId();
  outbound.set("x-trace-id", fresh);
  return fresh;
}

function mintTraceId(): string {
  // 32 lowercase hex chars (W3C format). Avoid crypto for parity
  // with the rest of the slice; collisions are extremely unlikely on
  // a single-process dev env.
  let out = "";
  while (out.length < 32) {
    out += Math.floor(Math.random() * 0x1_0000_0000)
      .toString(16)
      .padStart(8, "0");
  }
  return out.slice(0, 32);
}
