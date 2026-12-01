import { adminApiFetch } from "@/lib/api";
import { errorResponse, forwardResponse, isJSON, isSameOrigin } from "@/lib/bff";

const allowed = new Set(["start", "pause", "stop", "retry", "reindex", "backfill_categories"]);

export async function POST(
  request: Request,
  { params }: { params: Promise<{ source: string }> },
) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  if (!isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { source } = await params;
  const payload = (await request.json().catch(() => null)) as {
    command?: unknown;
    args?: unknown;
    reason?: unknown;
  } | null;
  if (!payload || typeof payload.command !== "string" || !allowed.has(payload.command)) {
    return errorResponse(
      400,
      "Invalid Command",
      "command must be start, pause, stop, retry, reindex, or backfill_categories.",
    );
  }

  const response = await adminApiFetch(
    `/api/v1/admin/sources/${encodeURIComponent(source)}/commands`,
    {
      method: "POST",
      cookie: request.headers.get("cookie") ?? "",
      body: {
        command: payload.command,
        args: payload.args ?? {},
        reason: typeof payload.reason === "string" ? payload.reason : "",
      },
    },
  );
  return forwardResponse(response);
}
