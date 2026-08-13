/**
 * Root layout.
 *
 * The BFF is the only origin the browser talks to (ADR 0004). The
 * shell is intentionally minimal for slice 1: a header with a
 * language placeholder and a slot. No client-side fetch here —
 * any data the shell needs comes from server-side calls via the
 * `callIdentity` wrapper.
 */

import type { Metadata } from "next";
import type { ReactNode } from "react";

export const metadata: Metadata = {
  title: "Wishlist",
  description: "Wishlist web app",
};

export default function RootLayout({
  children,
}: {
  children: ReactNode;
}) {
  return (
    <html lang="en">
      <body
        style={{
          margin: 0,
          fontFamily: "system-ui, -apple-system, sans-serif",
          color: "#1a1a1a",
          background: "#fafafa",
        }}
      >
        <header
          style={{
            padding: "12px 24px",
            borderBottom: "1px solid #e5e5e5",
            background: "#fff",
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
          }}
        >
          <a
            href="/"
            style={{
              fontWeight: 600,
              color: "#1a1a1a",
              textDecoration: "none",
            }}
          >
            Wishlist
          </a>
          <span style={{ color: "#666", fontSize: 14 }}>en-US</span>
        </header>
        <main style={{ maxWidth: 720, margin: "0 auto", padding: "24px" }}>
          {children}
        </main>
      </body>
    </html>
  );
}
