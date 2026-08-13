/**
 * POST /api/auth/logout
 *
 * Revokes the current session via identity and clears the cookies
 * on the browser.
 *
 * CSRF is forwarded by `callIdentity` automatically: it reads the
 * non-HttpOnly `__Host-csrf` cookie from the inbound request and
 * sets it as `X-CSRF-Token` on the outbound call to identity. The
 * BFF therefore does not duplicate the CSRF check — identity is
 * the authoritative validator.
 *
 * This works for both the form-driven flow (browser POSTs to
 * `/api/auth/logout`, the cookie is `Secure`, `HttpOnly`, etc.
 * except `__Host-csrf` which is non-HttpOnly by contract) and the
 * JSON-API flow (the caller's `X-CSRF-Token` header is forwarded
 * as-is).
 */

import { callIdentity } from "@/lib/server/fetch";
import { BffError, problemResponse } from "@/lib/server/errors";
import { clearCsrfCookieHeader, clearSessionCookieHeader } from "@/lib/server/session";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function POST(req: Request): Promise<Response> {
  try {
    await callIdentity<unknown>({
      method: "POST",
      path: "/v1/auth/logout",
      incomingHeaders: req.headers,
    });

    const headers = new Headers();
    headers.append("Set-Cookie", clearSessionCookieHeader());
    headers.append("Set-Cookie", clearCsrfCookieHeader());
    return new Response(null, { status: 204, headers });
  } catch (err) {
    if (err instanceof BffError) return problemResponse(err);
    throw err;
  }
}
