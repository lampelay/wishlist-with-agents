/**
 * Auth guard.
 *
 * Slice-1 rule: only `/wishlists` is protected. Anonymous users
 * hitting `/wishlists` are redirected to `/login` with a `next`
 * hint. The session cookie is read here; the authoritative check
 * (session not revoked) is identity's responsibility on the
 * proxied `/api/users/me` call.
 *
 * Note: the middleware runs on the edge. We do not import
 * `lib/server/*` here because those files use Node-only APIs
 * (`crypto`, `Headers#getSetCookie` not available on edge).
 * Cookie parsing is reproduced minimally below.
 *
 * Per ADR 0004: "Токены доступа не в localStorage". Cookies only.
 */

import { NextResponse, type NextRequest } from "next/server";

const SESSION_COOKIE_NAME = process.env.SESSION_COOKIE_NAME ?? "__Host-session";

export const config = {
  matcher: ["/wishlists/:path*"],
};

export function middleware(req: NextRequest): NextResponse {
  const cookie = req.cookies.get(SESSION_COOKIE_NAME);
  if (cookie && cookie.value && cookie.value.length > 0) {
    return NextResponse.next();
  }
  const url = req.nextUrl.clone();
  url.pathname = "/login";
  url.searchParams.set("next", req.nextUrl.pathname);
  return NextResponse.redirect(url);
}
