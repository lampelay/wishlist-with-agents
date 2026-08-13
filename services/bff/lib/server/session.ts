/**
 * Session helpers — read-only server-side view of the cookie jar.
 *
 * The BFF does NOT verify the session value: identity does. The BFF
 * only:
 *   1. Reads `__Host-session` from the inbound cookies (purely for
 *      "is the user logged in?" questions and for forwarding).
 *   2. Forwards the cookie to identity, which either accepts it or
 *      returns 401.
 *
 * There is no JWT decode here. ADR 0004: "Внутренние сервисы
 * извлекают `userId` исключительно из проверенного JWT". The BFF
 * forwards; identity validates.
 */

import { env } from "./env";

/**
 * Minimal subset of the `Headers` interface we need to read a
 * cookie. Used instead of `Headers` so the helper is compatible
 * with both the Node `Headers` and the Next.js `ReadonlyHeaders`
 * returned by `next/headers`.
 */
type HeadersLike = { get(name: string): string | null };

/**
 * Returns the raw session cookie value or `null` if the user is
 * unauthenticated. The value is opaque to the BFF — identity is the
 * sole validator.
 */
export function readSessionCookie(headers: HeadersLike): string | null {
  return readCookie(headers, env.SESSION_COOKIE_NAME);
}

/**
 * Returns the raw CSRF cookie value or `null`. The contract pins
 * this cookie as non-HttpOnly so the browser can read it and echo
 * it back as `X-CSRF-Token`. Identity compares the two in constant
 * time server-side.
 */
export function readCsrfCookie(headers: HeadersLike): string | null {
  return readCookie(headers, env.CSRF_COOKIE_NAME);
}

/**
 * Build a `Set-Cookie` header that clears the session cookie on
 * the browser. Used by `/api/auth/logout` mirroring identity's
 * `ClearSessionCookie`.
 */
export function clearSessionCookieHeader(): string {
  const name = env.SESSION_COOKIE_NAME;
  const parts = [`${name}=`, "Path=/", "Max-Age=0"];
  if (env.COOKIE_SECURE) parts.push("Secure");
  parts.push("SameSite=Lax");
  return parts.join("; ");
}

/**
 * Build a `Set-Cookie` header that clears the CSRF cookie.
 */
export function clearCsrfCookieHeader(): string {
  const name = env.CSRF_COOKIE_NAME;
  const parts = [`${name}=`, "Path=/", "Max-Age=0"];
  if (env.COOKIE_SECURE) parts.push("Secure");
  parts.push("SameSite=Lax");
  return parts.join("; ");
}

function readCookie(headers: HeadersLike, name: string): string | null {
  const raw = headers.get("cookie");
  if (!raw) return null;
  for (const pair of raw.split(";")) {
    const trimmed = pair.trim();
    const eq = trimmed.indexOf("=");
    if (eq < 0) continue;
    if (trimmed.slice(0, eq).trim() === name) {
      const value = trimmed.slice(eq + 1).trim();
      return value.length > 0 ? value : null;
    }
  }
  return null;
}
