const DEFAULT_HUBEL_API_URL = "http://localhost:3000";

// Server-side only. This module must never be imported by a client component.
export const HUBEL_API_URL: string = (
  process.env.HUBEL_API_URL ?? DEFAULT_HUBEL_API_URL
).replace(/\/$/, "");

// Required: the TruAuth sign-in page. The app shows a configuration error
// rather than guessing a login path.
export const TRUAUTH_LOGIN_URL: string = process.env.TRUAUTH_LOGIN_URL ?? "";

// Public origin of this admin app, used for redirects and same-origin checks.
export const ADMIN_BASE_URL: string = (
  process.env.ADMIN_BASE_URL ?? "http://localhost:3001"
).replace(/\/$/, "");
