/**
 * POST /api/auth/register
 *
 * Proxies to `identity` `POST /v1/auth/register`. Mirrors
 * `Set-Cookie` from identity to the browser. Accepts both
 * form-encoded and JSON bodies.
 *
 * Form flow (used by the `/register` page): on success returns
 * 303 redirect to `/wishlists` with `Set-Cookie` attached. On
 * failure redirects back to `/register?error=<detail>`.
 *
 * JSON flow: returns 200 with `AuthView` JSON on success.
 *
 * Idempotency: the BFF mints a ULID per request so a retry after
 * a network blip does not double-register. The form-driven flow
 * also accepts a hidden `idempotencyKey` field rendered into the
 * page so the same logical submission keeps the same key across
 * a browser retry.
 */

import { callIdentity } from "@/lib/server/fetch";
import { BffError, problemResponse } from "@/lib/server/errors";
import { mintTraceId } from "@/lib/server/trace";
import type { AuthFormLike, AuthResult, AuthView } from "@/lib/contract/types";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

async function readBody(req: Request): Promise<{
  body: AuthFormLike | undefined;
  form: URLSearchParams | undefined;
  isForm: boolean;
}> {
  const ct = req.headers.get("Content-Type") ?? "";
  const isForm = ct.includes("application/x-www-form-urlencoded");
  if (isForm) {
    const text = await req.text();
    return { body: undefined, form: new URLSearchParams(text), isForm };
  }
  if (ct.includes("application/json")) {
    return {
      body: (await req.json()) as AuthFormLike,
      form: undefined,
      isForm: false,
    };
  }
  return { body: undefined, form: new URLSearchParams(), isForm: isForm };
}

export async function POST(req: Request): Promise<Response> {
  const incoming = req.headers;
  let parsed: Awaited<ReturnType<typeof readBody>>;
  try {
    parsed = await readBody(req);
  } catch {
    return problemResponse(
      new BffError({
        status: 400,
        code: "https://errors.wishlist.local/validation-failed",
        title: "Bad request",
        detail: "Could not parse request body.",
        traceId: mintTraceId(),
      }),
    );
  }

  // Optional caller-supplied idempotency key (for deterministic
  // dedup of a form re-submit on a flaky network).
  const callerKey = parsed.form?.get("idempotencyKey");
  const idempotencyKey =
    typeof callerKey === "string" && callerKey.length > 0 ? callerKey : undefined;

  try {
    const upstream = await callIdentity<AuthResult>({
      method: "POST",
      path: "/v1/auth/register",
      incomingHeaders: incoming,
      forwardSession: false,
      body: parsed.body,
      formBody: parsed.form,
      idempotencyKey,
    });

    if (parsed.isForm) {
      const headers = new Headers({ Location: "/wishlists" });
      for (const c of upstream.headers.getSetCookie()) {
        headers.append("Set-Cookie", c);
      }
      return new Response(null, { status: 303, headers });
    }

    const responseHeaders = new Headers({
      "Content-Type": "application/json",
    });
    for (const c of upstream.headers.getSetCookie()) {
      responseHeaders.append("Set-Cookie", c);
    }
    const view: AuthView = {
      user: {
        id: upstream.body.user.id,
        displayName: upstream.body.user.displayName,
      },
      redirectTo: "/wishlists",
    };
    return new Response(JSON.stringify(view), {
      status: 200,
      headers: responseHeaders,
    });
  } catch (err) {
    if (err instanceof BffError) {
      if (parsed.isForm && (err.status === 409 || err.status === 422)) {
        const detail = err.detail ?? err.title ?? "Registration failed";
        const headers = new Headers({
          Location: `/register?error=${encodeURIComponent(detail)}`,
        });
        return new Response(null, { status: 303, headers });
      }
      return problemResponse(err);
    }
    throw err;
  }
}
