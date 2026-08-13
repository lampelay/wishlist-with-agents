/**
 * /wishlists — protected page (see middleware.ts).
 *
 * Slice-1 stub UI:
 *   * Greets the user by `displayName` (read from `/api/users/me`).
 *   * Shows a "Log out" button that POSTs to `/api/auth/logout`.
 *     The BFF route handler reads the CSRF cookie and forwards
 *     it as `X-CSRF-Token` to identity — the browser does not
 *     need to set the header.
 *   * Renders a placeholder line saying the wishlist area is
 *     "coming soon" — the real CRUD lands in slice 2.
 *
 * No CRUD. No client-side data fetching. The server fetches
 * `/api/users/me` via the same BFF it owns — this keeps the
 * "browser never sees identity's URL" rule intact.
 */

import { headers } from "next/headers";
import { redirect } from "next/navigation";
import type { UserPublicView } from "@/lib/contract/types";

export const dynamic = "force-dynamic";

export default async function WishlistsPage(): Promise<React.ReactElement> {
  const reqHeaders = await headers();
  const me = await fetchMe(reqHeaders);
  if (!me) {
    // The middleware already redirects unauthenticated users, but
    // identity could still 401 if the cookie is stale. Send the
    // user to /login.
    redirect("/login");
  }

  // The logout form POSTs to `/api/auth/logout`. The BFF route
  // handler reads the CSRF cookie from the request and forwards
  // it as `X-CSRF-Token` to identity. The browser does not need
  // to include the token in the form.

  return (
    <section>
      <h1 style={{ marginTop: 0 }}>Hello, {me.displayName}</h1>
      <p style={{ color: "#666" }}>Your wishlists will appear here.</p>
      <div
        style={{
          marginTop: 24,
          padding: 24,
          border: "1px dashed #ccc",
          borderRadius: 8,
          textAlign: "center",
          color: "#888",
        }}
      >
        Здесь скоро появятся ваши вишлисты.
      </div>
      <form
        method="POST"
        action="/api/auth/logout"
        style={{ marginTop: 32 }}
      >
        <button
          type="submit"
          style={{
            padding: "8px 16px",
            background: "transparent",
            color: "#1a1a1a",
            border: "1px solid #1a1a1a",
            borderRadius: 4,
            cursor: "pointer",
          }}
        >
          Log out
        </button>
      </form>
    </section>
  );
}

/**
 * Reads the current user via the BFF's own `/api/users/me`
 * endpoint. The BFF proxies to identity, so the browser never
 * sees identity's URL even when the page is server-rendered.
 */
async function fetchMe(reqHeaders: Headers): Promise<UserPublicView | null> {
  const host = reqHeaders.get("x-forwarded-host") ?? reqHeaders.get("host") ?? "localhost:3000";
  const proto = reqHeaders.get("x-forwarded-proto") ?? "http";
  const url = `${proto}://${host}/api/users/me`;
  const cookie = reqHeaders.get("cookie") ?? "";
  try {
    const res = await fetch(url, {
      method: "GET",
      headers: { cookie },
      cache: "no-store",
    });
    if (res.status === 401) {
      // Surface as a soft redirect — handled by the caller.
      return null;
    }
    if (!res.ok) {
      // Any other failure is rendered as a generic page-level
      // error. We do NOT leak the upstream body to the user.
      return null;
    }
    const body = (await res.json()) as UserPublicView;
    return body;
  } catch {
    return null;
  }
}
