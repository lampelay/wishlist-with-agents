/**
 * Root page.
 *
 * Slice-1 routing logic: send logged-in users to `/wishlists`,
 * anonymous users to `/login`. Decision is purely server-side
 * based on the session cookie. The authoritative check is on the
 * next request (`/wishlists` will 401 against identity if the
 * cookie is stale).
 */

import { redirect } from "next/navigation";
import { headers } from "next/headers";
import { readSessionCookie } from "@/lib/server/session";

export const dynamic = "force-dynamic";

export default async function RootPage(): Promise<never> {
  const reqHeaders = await headers();
  if (readSessionCookie(reqHeaders)) {
    redirect("/wishlists");
  }
  redirect("/login");
}
