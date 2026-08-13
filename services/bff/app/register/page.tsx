/**
 * /register — server-rendered form.
 *
 * Posts to `/api/auth/register`. The hidden `idempotencyKey` is
 * a ULID minted per render — if the browser retries the form
 * (network blip) the same key reaches identity, which returns
 * the cached response.
 */

import { ulid } from "ulid";

export const dynamic = "force-dynamic";

interface PageProps {
  searchParams: Promise<{ error?: string }>;
}

export default async function RegisterPage({
  searchParams,
}: PageProps): Promise<React.ReactElement> {
  const params = await searchParams;
  const initialError = params.error ?? null;
  // ULID per render. Same key on resubmit protects against browser
  // double-submit while still being uniquely identifyable.
  const formIdempotencyKey = ulid();

  return (
    <section>
      <h1 style={{ marginTop: 0 }}>Create an account</h1>
      <form
        method="POST"
        action="/api/auth/register"
        style={{ display: "flex", flexDirection: "column", gap: 12 }}
      >
        <input type="hidden" name="idempotencyKey" value={formIdempotencyKey} />
        <Field
          label="Email"
          name="email"
          type="email"
          required
          autoComplete="email"
        />
        <Field
          label="Display name"
          name="displayName"
          type="text"
          required
          autoComplete="nickname"
          minLength={1}
          maxLength={64}
        />
        <Field
          label="Password (min 12 chars)"
          name="password"
          type="password"
          required
          autoComplete="new-password"
          minLength={12}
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
          Register
        </button>
      </form>
      <p style={{ marginTop: 24, fontSize: 14, color: "#666" }}>
        Already have an account? <a href="/login">Log in</a>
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
  minLength?: number;
  maxLength?: number;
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
        minLength={props.minLength}
        maxLength={props.maxLength}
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
