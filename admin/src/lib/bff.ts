import { ADMIN_BASE_URL } from "./env";

/** Same-origin check for BFF mutations. Absent Origin is allowed for curl/tests. */
export function isSameOrigin(request: Request): boolean {
  const origin = request.headers.get("origin");
  if (!origin) {
    return true;
  }
  return origin === ADMIN_BASE_URL;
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

/** Forwards a Go API response body and status unchanged. */
export async function forwardResponse(response: Response): Promise<Response> {
  const body = await response.text();
  return new Response(body, {
    status: response.status,
    headers: {
      "content-type": response.headers.get("content-type") ?? "application/json",
      "cache-control": "no-store",
    },
  });
}
