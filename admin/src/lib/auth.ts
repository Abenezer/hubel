import { redirect } from "next/navigation";

import { adminApiFetch } from "./api";
import { ADMIN_BASE_URL, TRUAUTH_LOGIN_URL } from "./env";
import type { AdminIdentity } from "./types";

/**
 * getAdminIdentity enforces the admin/owner role through the Go API on every
 * page request. Go remains the authorization authority; this only decides what
 * to render.
 */
export async function getAdminIdentity(): Promise<AdminIdentity> {
  const response = await adminApiFetch("/api/v1/admin/me");

  if (response.status === 401) {
    if (!TRUAUTH_LOGIN_URL) {
      throw new Error(
        "TRUAUTH_LOGIN_URL is not configured. Set it to the TruAuth sign-in page.",
      );
    }
    const returnTo = encodeURIComponent(ADMIN_BASE_URL);
    redirect(`${TRUAUTH_LOGIN_URL}?returnTo=${returnTo}`);
  }
  if (response.status === 403) {
    redirect("/forbidden");
  }
  if (!response.ok) {
    throw new Error(`Admin authentication failed with status ${response.status}`);
  }

  const body = (await response.json()) as { data: AdminIdentity };
  return body.data;
}
