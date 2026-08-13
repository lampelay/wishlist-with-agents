/**
 * Trace id minting.
 *
 * Used by server-side helpers that need to throw a `BffError`
 * before a request to identity has been issued (so no `traceparent`
 * exists to propagate). The minted id is opaque 32 hex chars, same
 * shape as the W3C trace-id. See `api-contracts` skill: "always
 * include the trace id".
 */

/**
 * Produces a 32-char lowercase hex string suitable for the `traceId`
 * field of a `Problem` document.
 */
export function mintTraceId(): string {
  let out = "";
  while (out.length < 32) {
    out += Math.floor(Math.random() * 0x1_0000_0000)
      .toString(16)
      .padStart(8, "0");
  }
  return out.slice(0, 32);
}
