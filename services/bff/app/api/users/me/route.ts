/**
 * GET /api/users/me
 *
 * Returns the current user for the cookie-authenticated session. The
 * route proxies `identity` `GET /v1/users/me` and forwards the
 * upstream `Set-Cookie` (identity may refresh the session on
 * sliding TTL).
 */

import { NextResponse } from "next/server";
import { callIdentity } from "@/lib/server/fetch";
import { BffError, problemResponse } from "@/lib/server/errors";
import { readSessionCookie } from "@/lib/server/session";
import type { UserPublic, UserPublicView } from "@/lib/contract/types";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function GET(req: Request): Promise<Response> {
  // Fast-fail: no session cookie → 401 without a round-trip.
  if (!readSessionCookie(req.headers)) {
    return problemResponse(
      new BffError({
        status: 401,
        code: "https://errors.wishlist.local/unauthorized",
        title: "Unauthorized",
        detail: "No session cookie.",
        traceId: mintTraceId(),
      }),
    );
  }

  try {
    const upstream = await callIdentity<UserPublic>({
      method: "GET",
      path: "/v1/users/me",
      incomingHeaders: req.headers,
    });

    const view: UserPublicView = {
      id: upstream.body.id,
      displayName: upstream.body.displayName,
    };
    const headers = new Headers({ "Content-Type": "application/json" });
    for (const c of upstream.headers.getSetCookie()) {
      headers.append("Set-Cookie", c);
    }
    return new Response(JSON.stringify(view), { status: 200, headers });
  } catch (err) {
    if (err instanceof BffError) return problemResponse(err);
    throw err;
  }
}

function mintTraceId(): string {
  let out = "";
  while (out.length < 32) {
    out += Math.floor(Math.random() * 0x1_0000_0000)
      .toString(16)
      .padStart(8, "0");
  }
  return out.slice(0, 32);
}

// Silence unused-import warning while keeping the runtime export.
void NextResponse;
