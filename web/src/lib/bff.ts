import { HUBEL_API_KEY, HUBEL_API_URL, HUBEL_AUTH_MODE } from "@/lib/env";

/** Same-origin check for BFF mutations. Absent Origin is allowed for curl/tests. */
export function isSameOrigin(request: Request): boolean {
  const origin = request.headers.get("origin");
  if (origin === null) {
    return true;
  }
  const host = request.headers.get("host");
  try {
    return new URL(origin).host === host;
  } catch {
    return false;
  }
}

export function isJSON(request: Request): boolean {
  const type = request.headers.get("content-type") ?? "";
  return type.toLowerCase().startsWith("application/json");
}

export function errorResponse(status: number, title: string, detail: string): Response {
  return Response.json(
    { error: { title, detail } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

/** Forwards a Hubel API response body and status unchanged. */
export async function forwardResponse(response: Response): Promise<Response> {
  const body = await response.text();
  const nullBody =
    response.status === 204 || response.status === 205 || response.status === 304;
  return new Response(nullBody ? null : body, {
    status: response.status,
    headers: {
      "content-type": response.headers.get("content-type") ?? "application/json",
      "cache-control": "no-store",
    },
  });
}

/**
 * proxyToHubel calls the Go API from the server only, forwarding the request
 * query string. In the default "session" mode it forwards the browser's session
 * cookie. In "api-key" mode with HUBEL_API_KEY set it authenticates with a
 * Bearer token instead and does not forward the cookie. The browser's
 * authorization header is never forwarded.
 */
export async function proxyToHubel(
  request: Request,
  path: string,
  init: { method?: string; body?: BodyInit | null } = {},
): Promise<Response> {
  const url = new URL(path, HUBEL_API_URL);
  url.search = new URL(request.url).search;

  const headers = new Headers();
  for (const name of ["content-type", "accept"]) {
    const value = request.headers.get(name);
    if (value) {
      headers.set(name, value);
    }
  }

  if (HUBEL_AUTH_MODE === "api-key" && HUBEL_API_KEY) {
    headers.set("authorization", `Bearer ${HUBEL_API_KEY}`);
  } else {
    const cookie = request.headers.get("cookie");
    if (cookie) {
      headers.set("cookie", cookie);
    }
  }

  let response: Response;
  try {
    response = await fetch(url, {
      method: init.method ?? "GET",
      headers,
      body: init.body,
      cache: "no-store",
    });
  } catch {
    return errorResponse(502, "Bad Gateway", "Hubel API is unavailable.");
  }

  return forwardResponse(response);
}
