/**
 * GET /api/healthz
 *
 * Aggregator: fans out to every service's `/readyz` in parallel
 * with a 2s budget (per `contracts/openapi/bff.yaml`). Returns
 * `ok` only when ALL dependencies are `ok`. Returns `degraded` or
 * `down` for the BFF itself if a fan-out fails.
 *
 * Slice 1: only `identity` is wired. Other services will register
 * here in their respective slices, gated by the existence of their
 * upstream URL. To keep the slice small and the contract-driven
 * path predictable, the env schema below is intentionally
 * permissive: missing service URLs produce `down` entries in the
 * response, not a hard 500.
 *
 * Returns:
 *   200 + `{status: "ok"}` when ALL services are ok.
 *   503 + `{status: "degraded"|"down"}` otherwise.
 *
 * Called by the gateway / k8s `readinessProbe` chain in slice 2.
 */

import { NextResponse } from "next/server";
import { env } from "@/lib/server/env";
import type { BffHealth } from "@/lib/contract/types";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const READYZ_TIMEOUT_MS = 2_000;

interface ServiceEntry {
  name: string;
  url: string | undefined;
}

function knownServices(): ServiceEntry[] {
  // Slice 1: identity is the only service up. The rest are listed
  // with `url: undefined` so the response surfaces them as `down`
  // rather than crashing — the contract says "BFF returns 503 when
  // at least one dependency is not ready", and a missing peer is
  // not ready.
  return [
    { name: "identity", url: env.IDENTITY_URL },
    { name: "wishlist", url: undefined },
    { name: "reservation", url: undefined },
    { name: "sharing", url: undefined },
    { name: "catalog", url: undefined },
    { name: "notification", url: undefined },
  ];
}

export async function GET(): Promise<Response> {
  const services = knownServices();
  const results = await Promise.all(
    services.map((s) => probe(s).then((r) => ({ name: s.name, ...r }))),
  );

  const allOk = results.every((r) => r.status === "ok");
  const anyDown = results.some((r) => r.status === "down");
  const body: BffHealth = {
    status: allOk ? "ok" : anyDown ? "down" : "degraded",
    services: results.map((r) => ({
      name: r.name,
      status: r.status,
      ...(r.latencyMs !== undefined ? { latencyMs: r.latencyMs } : {}),
    })),
  };
  return NextResponse.json(body, { status: allOk ? 200 : 503 });
}

async function probe(
  svc: ServiceEntry,
): Promise<{ status: "ok" | "down"; latencyMs?: number; error?: string }> {
  if (!svc.url) {
    return { status: "down", error: "service not wired in this slice" };
  }
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), READYZ_TIMEOUT_MS);
  const start = Date.now();
  try {
    const r = await fetch(new URL("/readyz", svc.url), {
      method: "GET",
      signal: ctrl.signal,
      cache: "no-store",
    });
    clearTimeout(timer);
    const latencyMs = Date.now() - start;
    if (!r.ok) return { status: "down", latencyMs };
    return { status: "ok", latencyMs };
  } catch {
    clearTimeout(timer);
    return { status: "down", latencyMs: Date.now() - start };
  }
}
