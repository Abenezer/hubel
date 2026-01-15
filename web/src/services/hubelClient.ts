import { HUBEL_API_KEY, HUBEL_API_URL, HUBEL_AUTH_MODE, HubelAuthMode } from "../lib/env";

export type HubelRequestOptions = {
  method?: string;
  headers?: HeadersInit;
  /**
   * Body can be a string or any JSON-serializable value. When an object is
   * provided it will be JSON encoded and Content-Type will be set.
   */
  body?: unknown;
  signal?: AbortSignal;
  /**
   * Optional override for how this request authenticates with the backend.
   * Defaults to HUBEL_AUTH_MODE.
   */
  authMode?: HubelAuthMode;
};

function buildURL(path: string): string {
  if (path.startsWith("http://") || path.startsWith("https://")) {
    return path;
  }

  const base = HUBEL_API_URL.endsWith("/") ? HUBEL_API_URL.slice(0, -1) : HUBEL_API_URL;
  const normalizedPath = path.startsWith("/") ? path : `/${path}`;
  return `${base}${normalizedPath}`;
}

/**
 * hubelApiFetch is the low-level wrapper around fetch for calling the Go API.
 *
 * It is designed to be used from Next.js route handlers / server components
 * (never directly from the browser) to ensure that API keys are not exposed.
 */
export async function hubelApiFetch(
  path: string,
  options: HubelRequestOptions = {},
): Promise<Response> {
  const url = buildURL(path);
  const headers = new Headers(options.headers);

  const body = options.body;
  let serializedBody: BodyInit | undefined;

  if (body !== undefined) {
    if (typeof body === "string" || body instanceof Blob || body instanceof ArrayBuffer) {
      serializedBody = body as BodyInit;
    } else {
      headers.set("Content-Type", "application/json");
      serializedBody = JSON.stringify(body);
    }
  }

  const authMode: HubelAuthMode = options.authMode ?? HUBEL_AUTH_MODE;

  // For server-to-server calls we can attach an API key. For session-mode
  // BFF routes we rely on forwarded cookies and do not add Authorization.
  if (authMode === "api-key" && HUBEL_API_KEY) {
    headers.set("Authorization", `Bearer ${HUBEL_API_KEY}`);
  }

  const response = await fetch(url, {
    method: options.method ?? (body ? "POST" : "GET"),
    headers,
    body: serializedBody,
    signal: options.signal,
    // Include cookies when running behind the Next.js BFF so that the backend
    // can perform session-based authentication.
    credentials: "include",
  });

  return response;
}

/**
 * Convenience helper for JSON APIs that returns the parsed body or throws on
 * non-2xx responses with the problem details attached.
 */
export async function hubelApiJson<T = unknown>(
  path: string,
  options: HubelRequestOptions = {},
): Promise<T> {
  const response = await hubelApiFetch(path, options);

  let data: unknown;
  try {
    data = await response.json();
  } catch {
    // If the server returned no body we still surface an error for non-2xx.
    if (!response.ok) {
      throw new Error(`Hubel API request failed with status ${response.status}`);
    }

    // Successful but empty body
    return undefined as T;
  }

  if (!response.ok) {
    const error = new Error(`Hubel API request failed with status ${response.status}`);
    (error as any).status = response.status;
    (error as any).body = data;
    throw error;
  }

  return data as T;
}

