import { adminApiFetch } from "@/lib/api";
import { errorResponse, forwardResponse, isJSON, isSameOrigin } from "@/lib/bff";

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
  const payload = (await request.json().catch(() => null)) as unknown;
  if (!payload || typeof payload !== "object" || Array.isArray(payload)) {
    return errorResponse(400, "Invalid Survey", "Expected a JSON object.");
  }

  const response = await adminApiFetch(
    `/api/v1/admin/sources/${encodeURIComponent(source)}/survey`,
    {
      method: "POST",
      cookie: request.headers.get("cookie") ?? "",
      body: payload,
    },
  );
  return forwardResponse(response);
}
