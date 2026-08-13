/**
 * GET /api/wishlists
 *
 * Slice-1 stub. Per `contracts/openapi/bff.yaml` this returns
 * `WishlistPageStub` — always empty items, `nextCursor: null`.
 * Slice 2 (OPEN_QUESTIONS.md #4) replaces this with a real
 * aggregator that calls `wishlist` with cursor pagination.
 *
 * The endpoint still requires a session: the page is only
 * meaningful for logged-in users. We do not, however, fan out to
 * any downstream service — the response body is fixed.
 */

import { NextResponse } from "next/server";
import { BffError, problemResponse } from "@/lib/server/errors";
import { readSessionCookie } from "@/lib/server/session";
import type { WishlistPageStub } from "@/lib/contract/types";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function GET(req: Request): Promise<Response> {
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

  const body: WishlistPageStub = {
    items: [],
    nextCursor: null,
  };
  return NextResponse.json(body);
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
