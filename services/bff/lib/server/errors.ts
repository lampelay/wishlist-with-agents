/**
 * BFF error envelope.
 *
 * The BFF does not invent a new error shape. It accepts identity's
 * `application/problem+json` (per `contracts/common/errors.yaml`,
 * RFC 9457) and re-emits it to the browser with the traceId
 * propagated. The browser-facing contract is `Problem` in
 * `contracts/openapi/bff.yaml`.
 *
 * `BffError` is internal: it carries enough context for the route
 * handler to (a) write the response status, (b) forward the
 * upstream `Set-Cookie` if any, and (c) never echo a stack trace.
 *
 * AGENTS.md: "Единый формат ошибок с `traceId`".
 */

import type { FieldError, Problem } from "../contract/types";

export interface BffErrorOptions {
  /** HTTP status to return to the browser. */
  status: number;
  /** Stable machine-readable code. Either the Problem `type` URL (preferred) or a short slug. */
  code: string;
  /** Optional human-readable title. */
  title?: string;
  /** Optional human-readable detail. NEVER include PII, SQL, or stack traces. */
  detail?: string;
  /** Per-field validation errors when applicable. */
  errors?: FieldError[];
  /** Trace id of the failing request. */
  traceId: string;
  /** Original cause (logged but never leaked). */
  cause?: unknown;
  /** Upstream response headers (e.g. for `Set-Cookie` on login). */
  upstreamHeaders?: Headers;
}

export class BffError extends Error {
  readonly status: number;
  readonly code: string;
  readonly title?: string;
  readonly detail?: string;
  readonly errors?: FieldError[];
  readonly traceId: string;
  readonly upstreamHeaders?: Headers;

  constructor(opts: BffErrorOptions) {
    super(opts.detail ?? opts.title ?? opts.code);
    this.name = "BffError";
    this.status = opts.status;
    this.code = opts.code;
    this.title = opts.title;
    this.detail = opts.detail;
    this.errors = opts.errors;
    this.traceId = opts.traceId;
    this.cause = opts.cause;
    this.upstreamHeaders = opts.upstreamHeaders;
  }

  /**
   * Render this error as RFC 9457 `application/problem+json`. The
   * shape is identical to `Problem` in `bff.yaml` — that is the
   * contract; the browser expects this shape.
   */
  toProblem(): Problem {
    const problem: Problem = {
      type: this.code,
      title: this.title ?? defaultTitle(this.status),
      status: this.status,
      traceId: this.traceId,
    };
    if (this.detail !== undefined) problem.detail = this.detail;
    if (this.errors !== undefined) problem.errors = this.errors;
    return problem;
  }
}

function defaultTitle(status: number): string {
  switch (status) {
    case 400:
      return "Bad request";
    case 401:
      return "Unauthorized";
    case 403:
      return "Forbidden";
    case 404:
      return "Not found";
    case 409:
      return "Conflict";
    case 422:
      return "Validation failed";
    case 429:
      return "Too many requests";
    case 502:
      return "Upstream unreachable";
    case 503:
      return "Service unavailable";
    case 504:
      return "Upstream timeout";
    default:
      return status >= 500 ? "Server error" : "Request failed";
  }
}

/**
 * Convenience: render a `BffError` to a `Response` with the canonical
 * Content-Type and (when provided) forwarded `Set-Cookie` headers.
 *
 * Route handlers should call this from their `catch` blocks. They
 * MUST NOT construct a Problem from scratch — that drifts from the
 * contract.
 */
export function problemResponse(err: BffError): Response {
  const headers = new Headers({
    "Content-Type": "application/problem+json; charset=utf-8",
  });
  if (err.upstreamHeaders) {
    // Forward Set-Cookie so that login/register can flip the session
    // cookie on the browser. Only this header is forwarded; other
    // upstream headers are not meant for the browser.
    const setCookie = err.upstreamHeaders.get("Set-Cookie");
    if (setCookie) {
      headers.append("Set-Cookie", setCookie);
    }
  }
  return new Response(JSON.stringify(err.toProblem()), {
    status: err.status,
    headers,
  });
}
