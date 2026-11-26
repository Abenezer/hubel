import { cookies } from "next/headers";

import { HUBEL_API_URL } from "./env";

export class ApiError extends Error {
  status: number;
  detail?: string;

  constructor(status: number, message: string, detail?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.detail = detail;
  }
}

export type AdminFetchOptions = {
  method?: string;
  body?: unknown;
  /** Explicit cookie header, used by BFF routes to forward the browser's. */
  cookie?: string;
  signal?: AbortSignal;
};

/**
 * adminApiFetch calls the Go API from the server only. The browser's TruAuth
 * cookie is forwarded; no API key is ever used or exposed.
 */
export async function adminApiFetch(
  path: string,
  options: AdminFetchOptions = {},
): Promise<Response> {
  const headers = new Headers();
  const cookie = options.cookie ?? (await cookies()).toString();
  if (cookie) {
    headers.set("cookie", cookie);
  }

  let body: BodyInit | undefined;
  if (options.body !== undefined) {
    headers.set("content-type", "application/json");
    body = JSON.stringify(options.body);
  }

  const url = path.startsWith("http") ? path : `${HUBEL_API_URL}${path}`;
  return fetch(url, {
    method: options.method ?? (body ? "POST" : "GET"),
    headers,
    body,
    cache: "no-store",
    signal: options.signal,
  });
}

export async function adminApiJson<T>(
  path: string,
  options: AdminFetchOptions = {},
): Promise<T> {
  const response = await adminApiFetch(path, options);
  const text = await response.text();
  let payload: unknown = undefined;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = undefined;
    }
  }
  if (!response.ok) {
    const detail =
      payload && typeof payload === "object" && "detail" in payload
        ? String((payload as { detail?: unknown }).detail ?? "")
        : undefined;
    throw new ApiError(response.status, `API request failed (${response.status})`, detail);
  }
  return payload as T;
}
