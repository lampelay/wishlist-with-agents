/**
 * Environment validation.
 *
 * AGENTS.md mandates: "Конфиг из env с валидацией схемы и падением при
 * старте". This file is the only place env reads happen; everything
 * else imports from `env` and gets a typed, validated view.
 *
 * Pattern: read once at module load, fail-fast if a required key is
 * missing or malformed. Process exits with a structured log line.
 */

import { z } from "zod";

const RawEnvSchema = z.object({
  IDENTITY_URL: z.string().url("IDENTITY_URL must be a valid URL"),
  BFF_PORT: z
    .string()
    .default("3000")
    .transform((v) => Number.parseInt(v, 10))
    .pipe(z.number().int().positive()),
  SESSION_COOKIE_NAME: z.string().default("__Host-session"),
  CSRF_COOKIE_NAME: z.string().default("__Host-csrf"),
  COOKIE_SECURE: z
    .string()
    .default("false")
    .transform((v) => v === "true" || v === "1"),
  OTEL_EXPORTER_OTLP_ENDPOINT: z.string().optional().default(""),
  NODE_ENV: z
    .enum(["development", "production", "test"])
    .default("development"),
});

export type Env = z.infer<typeof RawEnvSchema>;

function loadEnv(): Env {
  const parsed = RawEnvSchema.safeParse(process.env);
  if (!parsed.success) {
    // Structured error; the process exits before serving traffic.
    const issues = parsed.error.issues
      .map((i) => `${i.path.join(".")}: ${i.message}`)
      .join("; ");
    // eslint-disable-next-line no-console
    console.error(
      JSON.stringify({
        level: "fatal",
        msg: "invalid environment",
        component: "bff",
        issues,
      }),
    );
    process.exit(1);
  }
  return parsed.data;
}

export const env: Env = loadEnv();
