const DEFAULT_HUBEL_API_URL = "http://localhost:3000";

// HUBEL_API_URL is the base URL for the Go backend.
// In development this typically points at http://localhost:3000.
export const HUBEL_API_URL: string =
  process.env.HUBEL_API_URL ?? DEFAULT_HUBEL_API_URL;

// HUBEL_API_KEY is an optional API key used for server-to-server calls from
// Next.js route handlers to the backend. It MUST NOT be exposed to the browser.
export const HUBEL_API_KEY: string | undefined = process.env.HUBEL_API_KEY;

// HUBEL_AUTH_MODE controls how BFF routes authenticate with the backend.
// - "session" (default): rely on cookies forwarded from the browser
// - "api-key": use HUBEL_API_KEY for server-to-server calls
export type HubelAuthMode = "session" | "api-key";

export const HUBEL_AUTH_MODE: HubelAuthMode =
  (process.env.HUBEL_AUTH_MODE as HubelAuthMode) || "session";

