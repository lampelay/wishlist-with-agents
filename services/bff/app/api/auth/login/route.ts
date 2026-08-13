/**
 * POST /api/auth/login
 *
 * Proxies to `identity` `POST /v1/auth/login`. The route supports
 * two request shapes:
 *
 *   * Form-encoded (`Content-Type: application/x-www-form-urlencoded`,
 *     e.g. browser submitting the `/login` form). On success the
 *     route returns a 303 redirect to `/wishlists` (or `next` if
 *     provided) with identity's `Set-Cookie` forwarded. On failure
 *     it redirects back to `/login?error=<detail>` so the user
 *     sees a one-line message instead of a raw JSON Problem.
 *
 *   * JSON (`Content-Type: application/json`). On success returns
 *     200 with `AuthView` JSON. On failure returns 4xx with the
 *     upstream `Problem` envelope — this is the
 *     machine-readable path used by the future client SDK.
 *
 * The browser never sees identity's URL. The session cookie is
 * set on the browser by the `Set-Cookie` header we forward.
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

  // Capture the `next` redirect hint for the form flow.
  const next = sanitizeNext(parsed.form?.get("next"));

  try {
    const upstream = await callIdentity<AuthResult>({
      method: "POST",
      path: "/v1/auth/login",
      incomingHeaders: incoming,
      forwardSession: false,
      body: parsed.body,
      formBody: parsed.form,
    });

    if (parsed.isForm) {
      // 303 redirect: form-driven flow. Set-Cookie carries the
      // session and CSRF companion cookies.
      const headers = new Headers({ Location: next ?? "/wishlists" });
      for (const c of upstream.headers.getSetCookie()) {
        headers.append("Set-Cookie", c);
      }
      return new Response(null, { status: 303, headers });
    }

    // JSON flow.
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
      if (parsed.isForm && (err.status === 401 || err.status === 422)) {
        // Soft redirect for the form flow so the user sees a
        // message in the page rather than a raw Problem.
        const detail = err.detail ?? err.title ?? "Login failed";
        const headers = new Headers({
          Location: `/login?error=${encodeURIComponent(detail)}${
            next ? `&next=${encodeURIComponent(next)}` : ""
          }`,
        });
        return new Response(null, { status: 303, headers });
      }
      return problemResponse(err);
    }
    throw err;
  }
}

/**
 * Open-redirect defence: the `next` value is restricted to paths
 * that start with `/`, do not start with `//`, and do not contain
 * `:`. Anything else is discarded.
 */
function sanitizeNext(input: string | null | undefined): string | null {
  if (!input) return null;
  if (!input.startsWith("/")) return null;
  if (input.startsWith("//")) return null;
  if (input.includes(":")) return null;
  return input;
}
