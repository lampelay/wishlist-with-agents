/**
 * /login — server-rendered form.
 *
 * The form POSTs directly to `/api/auth/login` (handled by the
 * BFF route handler that proxies to identity). The route handler
 * is responsible for forwarding `Set-Cookie` on the 303 redirect.
 *
 * That keeps the server-action surface thin: we just render the
 * form. No additional server-side fetch is needed in the action.
 *
 * CSRF posture: `POST /v1/auth/login` on identity does NOT require
 * `X-CSRF-Token` (the CSRF protection is for mutating endpoints
 * that operate on an existing session — see identity.yaml
 * `/v1/auth/login` security: []). No CSRF token in the form.
 */

export const dynamic = "force-dynamic";

interface PageProps {
  searchParams: Promise<{ next?: string; error?: string }>;
}

export default async function LoginPage({
  searchParams,
}: PageProps): Promise<React.ReactElement> {
  const params = await searchParams;
  const next = sanitizeNext(params.next);
  const initialError = params.error ?? null;

  return (
    <section>
      <h1 style={{ marginTop: 0 }}>Log in</h1>
      <form
        method="POST"
        action="/api/auth/login"
        style={{ display: "flex", flexDirection: "column", gap: 12 }}
      >
        {next ? <input type="hidden" name="next" value={next} /> : null}
        <Field
          label="Email"
          name="email"
          type="email"
          required
          autoComplete="email"
        />
        <Field
          label="Password"
          name="password"
          type="password"
          required
          autoComplete="current-password"
        />
        {initialError ? (
          <p
            role="alert"
            style={{ color: "#b91c1c", margin: 0, fontSize: 14 }}
          >
            {initialError}
          </p>
        ) : null}
        <button
          type="submit"
          style={{
            padding: "10px 20px",
            background: "#1a1a1a",
            color: "#fff",
            border: "none",
            borderRadius: 4,
            cursor: "pointer",
          }}
        >
          Log in
        </button>
      </form>
      <p style={{ marginTop: 24, fontSize: 14, color: "#666" }}>
        No account? <a href="/register">Register</a>
      </p>
    </section>
  );
}

function Field(props: {
  label: string;
  name: string;
  type: string;
  required?: boolean;
  autoComplete?: string;
}): React.ReactElement {
  return (
    <label style={{ display: "block" }}>
      <span style={{ display: "block", fontSize: 13, marginBottom: 4 }}>
        {props.label}
      </span>
      <input
        name={props.name}
        type={props.type}
        required={props.required}
        autoComplete={props.autoComplete}
        style={{
          width: "100%",
          padding: "8px 10px",
          border: "1px solid #ccc",
          borderRadius: 4,
          fontSize: 14,
          boxSizing: "border-box",
        }}
      />
    </label>
  );
}

/**
 * Open-redirect defence: the `next` query parameter is restricted
 * to paths that start with `/` and do not contain `//` or `:`.
 */
function sanitizeNext(input: string | undefined): string | null {
  if (!input) return null;
  if (!input.startsWith("/")) return null;
  if (input.startsWith("//")) return null;
  if (input.includes(":")) return null;
  return input;
}
